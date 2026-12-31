package exchange

import (
	"encoding/json"
	"fmt"
	"math"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/gorilla/websocket"
)

// depthbook.go — 幣安 USDⓈ-M 期貨的本地訂單簿(掛單牆用)。
//
// 每個幣訂閱 <symbol>@depth@500ms(增量推送,不吃 API 權重),在記憶體裡維持完整訂單簿,
// 同步步驟照幣安官方文件:
//  1. 先連上 WS、把增量事件先存起來
//  2. 用 REST /fapi/v1/depth?limit=1000 抓快照(權重 20;有限速,DepthSnapPerMin)
//  3. 丟掉 u < lastUpdateId 的事件;第一個套用的事件要 U ≤ lastUpdateId ≤ u
//  4. 之後每個事件的 pu 要等於上一個事件的 u,對不上 = 漏了 → 重抓快照
//  5. 數量 0 = 刪掉這個價位
//
// 幣分組連線(每條 DepthPerConn 個幣);幣池變動時只重連有變動的那幾組。
// 書只保留現價上下 DepthKeepPct 以內的價位,避免記憶體無限長。

const (
	DepthPerConn      = 50        // 每條 WS 連線訂閱幾個幣(幣安期貨上限 200 streams / 連線)
	DepthSnapPerMin   = 8         // 每分鐘最多抓幾個快照(limit=1000 權重 20 → 160 / 分鐘)
	DepthSnapLimit    = 1000      // 快照深度
	DepthKeepPct      = 25.0      // 書保留現價上下幾 % 的價位
	DepthRefreshAfter = time.Hour // 快照超過 1 小時、而且沒有別的快照要抓時,重抓一次
	depthBufMax       = 60        // 等快照時最多暫存幾個事件(約 30 秒;快照是當下抓的,更早的事件用不到)
)

// BookLevel 是訂單簿的一個價位。
type BookLevel struct {
	Px  float64
	Qty float64
}

type depthEvent struct {
	First, Final, Prev int64 // U, u, pu
	Bids, Asks         [][2]float64
}

type localBook struct {
	mu       sync.Mutex
	bids     map[float64]float64
	asks     map[float64]float64
	ready    bool  // 已套用快照
	first    bool  // 快照後還沒套用第一個事件
	snapID   int64 // 快照的 lastUpdateId
	lastU    int64 // 最後套用的事件 u
	buf      []depthEvent
	queued   bool // 已排進快照佇列
	lastEvt  time.Time
	snapAt   time.Time
	resyncs  int
	nApplied int
	// 快照涵蓋的範圍:快照只有前 1000 檔,範圍外的價位只會收到「有變動」的掛單,
	// 一直掛著不動的單(正是掛單牆要找的)看不到 → 對外只給這個範圍內的價位。
	snapLo float64 // 快照最低的買價
	snapHi float64 // 快照最高的賣價
}

// DepthBooks 管理所有幣的本地訂單簿。
type DepthBooks struct {
	client *Client

	mu     sync.RWMutex
	books  map[string]*localBook // coin → book
	groups []*depthGroup
	queue  []string // 等快照的幣(先進先出)

	connUp   map[int]bool
	lastMsg  time.Time
	snapOK   int
	snapFail int
	started  bool
}

type depthGroup struct {
	id    int
	coins []string
	stop  chan struct{}
}

// NewDepthBooks 建一個空的管理器;SetCoins 決定要追哪些幣,Start 開始跑。
func NewDepthBooks(c *Client) *DepthBooks {
	return &DepthBooks{client: c, books: map[string]*localBook{}, connUp: map[int]bool{}}
}

// Start 開始快照工作(連線由 SetCoins 建立)。
func (d *DepthBooks) Start() {
	d.mu.Lock()
	if d.started {
		d.mu.Unlock()
		return
	}
	d.started = true
	d.mu.Unlock()
	go d.snapLoop()
}

// SetCoins 設定要追的幣(依重要性排序)。已追的幣分組不動,只把移除的拿掉、新的補進有空位的組,
// 只有成員變動的組會重連(重連後這組的書要重抓快照)。
func (d *DepthBooks) SetCoins(coins []string) {
	want := map[string]bool{}
	for _, c := range coins {
		want[c] = true
	}
	d.mu.Lock()
	have := map[string]bool{}
	var changed []*depthGroup
	for _, g := range d.groups {
		keep := g.coins[:0:0]
		for _, c := range g.coins {
			if want[c] {
				keep = append(keep, c)
				have[c] = true
			} else {
				delete(d.books, c)
			}
		}
		if len(keep) != len(g.coins) {
			g.coins = keep
			changed = append(changed, g)
		}
	}
	for _, c := range coins {
		if have[c] {
			continue
		}
		var tgt *depthGroup
		for _, g := range d.groups {
			if len(g.coins) < DepthPerConn {
				tgt = g
				break
			}
		}
		if tgt == nil {
			tgt = &depthGroup{id: len(d.groups)}
			d.groups = append(d.groups, tgt)
		}
		tgt.coins = append(tgt.coins, c)
		have[c] = true
		if !containsGroup(changed, tgt) {
			changed = append(changed, tgt)
		}
	}
	var restart []*depthGroup
	for _, g := range changed {
		if g.stop != nil {
			close(g.stop)
			g.stop = nil
		}
		if len(g.coins) > 0 {
			g.stop = make(chan struct{})
			restart = append(restart, &depthGroup{id: g.id, coins: append([]string(nil), g.coins...), stop: g.stop})
		} else {
			delete(d.connUp, g.id)
		}
	}
	d.mu.Unlock()
	for _, g := range restart {
		go d.runGroup(g)
	}
}

func containsGroup(gs []*depthGroup, g *depthGroup) bool {
	for _, x := range gs {
		if x == g {
			return true
		}
	}
	return false
}

func (d *DepthBooks) runGroup(g *depthGroup) {
	backoff := time.Second
	for {
		select {
		case <-g.stop:
			return
		default:
		}
		err := d.connectGroup(g)
		d.mu.Lock()
		d.connUp[g.id] = false
		d.mu.Unlock()
		select {
		case <-g.stop:
			return
		default:
		}
		if err != nil {
			time.Sleep(backoff)
			if backoff < 30*time.Second {
				backoff *= 2
			}
			continue
		}
		backoff = time.Second
	}
}

func depthURL(coins []string) string {
	parts := make([]string, 0, len(coins))
	for _, c := range coins {
		parts = append(parts, strings.ToLower(c)+"usdt@depth@500ms")
	}
	return "wss://fstream.binance.com/stream?streams=" + strings.Join(parts, "/")
}

func (d *DepthBooks) connectGroup(g *depthGroup) error {
	c, _, err := websocket.DefaultDialer.Dial(depthURL(g.coins), nil)
	if err != nil {
		return err
	}
	defer c.Close()
	// 連上後這組的書全部重來:先暫存事件,排快照
	for _, coin := range g.coins {
		d.resetBook(coin)
	}
	d.mu.Lock()
	d.connUp[g.id] = true
	d.mu.Unlock()
	done := make(chan struct{})
	defer close(done)
	go func() { // stop 時關掉連線,讓 ReadMessage 返回;連線自己結束時這個 goroutine 也跟著結束
		select {
		case <-g.stop:
			c.Close()
		case <-done:
		}
	}()
	c.SetReadDeadline(time.Now().Add(90 * time.Second))
	for {
		_, msg, err := c.ReadMessage()
		if err != nil {
			return err
		}
		c.SetReadDeadline(time.Now().Add(90 * time.Second))
		coin, ev, ok := parseDepthMsg(msg)
		if !ok {
			continue
		}
		d.mu.Lock()
		d.lastMsg = time.Now()
		d.mu.Unlock()
		d.onEvent(coin, ev)
	}
}

// parseDepthMsg 解析 combined stream 的增量訊息。
func parseDepthMsg(msg []byte) (string, depthEvent, bool) {
	var env struct {
		Data struct {
			E     string     `json:"e"`
			S     string     `json:"s"`
			First int64      `json:"U"`
			Final int64      `json:"u"`
			Prev  int64      `json:"pu"`
			B     [][]string `json:"b"`
			A     [][]string `json:"a"`
		} `json:"data"`
	}
	if json.Unmarshal(msg, &env) != nil || env.Data.E != "depthUpdate" {
		return "", depthEvent{}, false
	}
	coin := coinFromSymbol(env.Data.S)
	if coin == "" {
		return "", depthEvent{}, false
	}
	return coin, depthEvent{First: env.Data.First, Final: env.Data.Final, Prev: env.Data.Prev,
		Bids: parseLevels(env.Data.B), Asks: parseLevels(env.Data.A)}, true
}

func parseLevels(in [][]string) [][2]float64 {
	out := make([][2]float64, 0, len(in))
	for _, lv := range in {
		if len(lv) < 2 {
			continue
		}
		p, e1 := strconv.ParseFloat(lv[0], 64)
		q, e2 := strconv.ParseFloat(lv[1], 64)
		if e1 == nil && e2 == nil && p > 0 {
			out = append(out, [2]float64{p, q})
		}
	}
	return out
}

func (d *DepthBooks) book(coin string) *localBook {
	d.mu.RLock()
	b := d.books[coin]
	d.mu.RUnlock()
	return b
}

// resetBook 把一本書設回「等快照」狀態並排進佇列。
func (d *DepthBooks) resetBook(coin string) {
	d.mu.Lock()
	b := d.books[coin]
	if b == nil {
		b = &localBook{}
		d.books[coin] = b
	}
	d.mu.Unlock()
	b.mu.Lock()
	b.ready, b.first, b.buf = false, false, nil
	b.bids, b.asks = nil, nil
	b.mu.Unlock()
	d.enqueue(coin)
}

func (d *DepthBooks) enqueue(coin string) {
	b := d.book(coin)
	if b == nil {
		return
	}
	b.mu.Lock()
	if b.queued {
		b.mu.Unlock()
		return
	}
	b.queued = true
	b.mu.Unlock()
	d.mu.Lock()
	d.queue = append(d.queue, coin)
	d.mu.Unlock()
}

// onEvent 套用一個增量事件(或在等快照時先暫存)。漏事件 → 重抓快照。
func (d *DepthBooks) onEvent(coin string, ev depthEvent) {
	b := d.book(coin)
	if b == nil {
		return
	}
	b.mu.Lock()
	b.lastEvt = time.Now()
	if !b.ready {
		b.buf = append(b.buf, ev)
		if len(b.buf) > depthBufMax {
			b.buf = b.buf[len(b.buf)-depthBufMax:]
		}
		b.mu.Unlock()
		return
	}
	ok := b.applyLocked(ev)
	b.mu.Unlock()
	if !ok {
		d.resync(coin, b, ev)
	}
}

// applyLocked 依同步規則套用事件;回傳 false = 序號對不上,要重抓快照。呼叫端持 b.mu。
func (b *localBook) applyLocked(ev depthEvent) bool {
	if b.first {
		if ev.Final < b.snapID {
			return true // 快照之前的舊事件,丟掉
		}
		if ev.First > b.snapID {
			return false // 快照跟第一個事件之間有缺口
		}
		b.first = false
	} else if ev.Prev != b.lastU {
		return false
	}
	for _, lv := range ev.Bids {
		setLevel(b.bids, lv)
	}
	for _, lv := range ev.Asks {
		setLevel(b.asks, lv)
	}
	b.lastU = ev.Final
	b.nApplied++
	if b.nApplied%50 == 0 {
		b.pruneLocked()
	}
	return true
}

func setLevel(m map[float64]float64, lv [2]float64) {
	if lv[1] <= 0 {
		delete(m, lv[0])
	} else {
		m[lv[0]] = lv[1]
	}
}

// pruneLocked 丟掉離現價太遠(> DepthKeepPct)、以及快照範圍外的價位(Book 本來就不給,留著只是佔記憶體)。
func (b *localBook) pruneLocked() {
	mid := midOf(b.bids, b.asks)
	if mid <= 0 {
		return
	}
	lo, hi := mid*(1-DepthKeepPct/100), mid*(1+DepthKeepPct/100)
	lo = math.Max(lo, b.snapLo)
	if b.snapHi > 0 {
		hi = math.Min(hi, b.snapHi)
	}
	for p := range b.bids {
		if p < lo {
			delete(b.bids, p)
		}
	}
	for p := range b.asks {
		if p > hi {
			delete(b.asks, p)
		}
	}
}

func midOf(bids, asks map[float64]float64) float64 {
	bb, ba := 0.0, math.MaxFloat64
	for p := range bids {
		if p > bb {
			bb = p
		}
	}
	for p := range asks {
		if p < ba {
			ba = p
		}
	}
	if bb <= 0 || ba == math.MaxFloat64 {
		return 0
	}
	return (bb + ba) / 2
}

func (d *DepthBooks) resync(coin string, b *localBook, ev depthEvent) {
	b.mu.Lock()
	b.ready, b.first = false, false
	b.buf = []depthEvent{ev}
	b.resyncs++
	b.mu.Unlock()
	d.enqueue(coin)
}

// snapLoop 依限速抓快照,套進書裡,再把暫存的事件接上去。
func (d *DepthBooks) snapLoop() {
	gap := time.Minute / DepthSnapPerMin
	for {
		time.Sleep(gap)
		d.mu.Lock()
		if len(d.queue) == 0 {
			old := d.stalestLocked(DepthRefreshAfter)
			d.mu.Unlock()
			if old != "" { // 沒事做時,把快照最舊的那本重抓(現價走遠了,快照範圍會變窄)
				if b := d.book(old); b != nil {
					b.mu.Lock()
					b.ready, b.first, b.buf = false, false, nil // 先暫存新事件,等快照
					b.mu.Unlock()
					d.enqueue(old)
				}
			}
			continue
		}
		coin := d.queue[0]
		d.queue = d.queue[1:]
		d.mu.Unlock()
		b := d.book(coin)
		if b == nil {
			continue // 已經不追了
		}
		id, bids, asks, err := d.client.BinanceDepthRaw(coin+"USDT", DepthSnapLimit)
		b.mu.Lock()
		b.queued = false
		b.mu.Unlock()
		if err != nil {
			d.mu.Lock()
			d.snapFail++
			d.mu.Unlock()
			d.enqueue(coin) // 之後再試(排到隊尾)
			continue
		}
		if !b.installSnapshot(id, bids, asks) {
			d.enqueue(coin)
			continue
		}
		d.mu.Lock()
		d.snapOK++
		d.mu.Unlock()
	}
}

// stalestLocked 回傳快照超過 age 最舊的那本書(沒有就空字串)。呼叫端持 d.mu。
func (d *DepthBooks) stalestLocked(age time.Duration) string {
	best, bestAt := "", time.Now().Add(-age)
	for coin, b := range d.books {
		b.mu.Lock()
		at, ok := b.snapAt, b.ready && !b.queued
		b.mu.Unlock()
		if ok && at.Before(bestAt) {
			best, bestAt = coin, at
		}
	}
	return best
}

// installSnapshot 套用快照並接上暫存事件;回傳 false = 暫存事件跟快照接不上(要再抓一次)。
func (b *localBook) installSnapshot(id int64, bids, asks []BookLevel) bool {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.bids = make(map[float64]float64, len(bids)*2)
	b.asks = make(map[float64]float64, len(asks)*2)
	for _, lv := range bids {
		b.bids[lv.Px] = lv.Qty
	}
	for _, lv := range asks {
		b.asks[lv.Px] = lv.Qty
	}
	b.snapID, b.lastU, b.first, b.ready = id, id, true, true
	b.snapAt = time.Now()
	b.snapLo, b.snapHi = 0, 0
	if len(bids) > 0 && len(asks) > 0 {
		b.snapLo, b.snapHi = bids[0].Px, asks[0].Px
		for _, lv := range bids {
			b.snapLo = math.Min(b.snapLo, lv.Px)
		}
		for _, lv := range asks {
			b.snapHi = math.Max(b.snapHi, lv.Px)
		}
	}
	buf := b.buf
	b.buf = nil
	for _, ev := range buf {
		if !b.applyLocked(ev) {
			b.ready, b.first = false, false
			b.buf = nil
			return false
		}
	}
	return true
}

// BinanceDepthRaw 抓 REST 訂單簿快照(原始價位 + lastUpdateId)。
func (c *Client) BinanceDepthRaw(symbol string, limit int) (int64, []BookLevel, []BookLevel, error) {
	url := fmt.Sprintf("%s/fapi/v1/depth?symbol=%s&limit=%d", binanceFapi, symbol, limit)
	var raw struct {
		LastUpdateID int64      `json:"lastUpdateId"`
		Bids         [][]string `json:"bids"`
		Asks         [][]string `json:"asks"`
	}
	if err := c.get(url, &raw); err != nil {
		return 0, nil, nil, err
	}
	if raw.LastUpdateID == 0 || len(raw.Bids) == 0 || len(raw.Asks) == 0 {
		return 0, nil, nil, fmt.Errorf("binance depth %s: empty", symbol)
	}
	conv := func(in [][]string) []BookLevel {
		out := make([]BookLevel, 0, len(in))
		for _, lv := range parseLevels(in) {
			out = append(out, BookLevel{lv[0], lv[1]})
		}
		return out
	}
	return raw.LastUpdateID, conv(raw.Bids), conv(raw.Asks), nil
}

// Book 回傳某幣目前的訂單簿(買單由高到低、賣單由低到高)。ok=false:還沒同步好。
func (d *DepthBooks) Book(coin string) (bids, asks []BookLevel, ok bool) {
	b := d.book(coin)
	if b == nil {
		return nil, nil, false
	}
	b.mu.Lock()
	if !b.ready {
		b.mu.Unlock()
		return nil, nil, false
	}
	bids = make([]BookLevel, 0, len(b.bids))
	for p, q := range b.bids {
		if p >= b.snapLo {
			bids = append(bids, BookLevel{p, q})
		}
	}
	asks = make([]BookLevel, 0, len(b.asks))
	for p, q := range b.asks {
		if b.snapHi <= 0 || p <= b.snapHi {
			asks = append(asks, BookLevel{p, q})
		}
	}
	b.mu.Unlock()
	sort.Slice(bids, func(i, j int) bool { return bids[i].Px > bids[j].Px })
	sort.Slice(asks, func(i, j int) bool { return asks[i].Px < asks[j].Px })
	if len(bids) == 0 || len(asks) == 0 {
		return nil, nil, false
	}
	return bids, asks, true
}

// DepthStatus 是給頁面看的連線 / 同步狀態。
type DepthStatus struct {
	Coins     int     `json:"coins"`      // 追幾個幣
	Ready     int     `json:"ready"`      // 已同步好的書
	Conns     int     `json:"conns"`      // 連線數
	ConnsUp   int     `json:"conns_up"`   // 連上的連線
	Queue     int     `json:"queue"`      // 等快照的幣
	LastMsgS  float64 `json:"last_msg_s"` // 最後一則推送距今幾秒(-1 = 從沒收到)
	SnapOK    int     `json:"snap_ok"`
	SnapFail  int     `json:"snap_fail"`
	Resyncs   int     `json:"resyncs"`   // 漏事件重抓快照的次數(累計)
	Receiving bool    `json:"receiving"` // 30 秒內有收到推送
}

// Status 回傳目前狀態。
func (d *DepthBooks) Status() DepthStatus {
	d.mu.RLock()
	st := DepthStatus{Coins: len(d.books), Queue: len(d.queue), SnapOK: d.snapOK, SnapFail: d.snapFail, LastMsgS: -1}
	for _, g := range d.groups {
		if len(g.coins) > 0 {
			st.Conns++
		}
	}
	for _, up := range d.connUp {
		if up {
			st.ConnsUp++
		}
	}
	if !d.lastMsg.IsZero() {
		st.LastMsgS = time.Since(d.lastMsg).Seconds()
		st.Receiving = st.LastMsgS < 30
	}
	books := make([]*localBook, 0, len(d.books))
	for _, b := range d.books {
		books = append(books, b)
	}
	d.mu.RUnlock()
	for _, b := range books {
		b.mu.Lock()
		if b.ready {
			st.Ready++
		}
		st.Resyncs += b.resyncs
		b.mu.Unlock()
	}
	return st
}

// OKXBookFull 抓 OKX 永續(<COIN>-USDT-SWAP)的深訂單簿,換算成幣的數量(張數 × ctVal)。
// 先用 books-full(最多 5000 檔),失敗再退回 books(400 檔)。給 BTC / ETH 這類幣安只看得到
// 現價附近一點點的幣補遠一點的掛單用。免費、公開,不吃幣安權重。
func (c *Client) OKXBookFull(coin string, ctVal float64) (bids, asks []BookLevel, err error) {
	if ctVal <= 0 {
		return nil, nil, fmt.Errorf("okx book %s: no ctVal", coin)
	}
	inst := coin + "-USDT-SWAP"
	var raw struct {
		Code string `json:"code"`
		Msg  string `json:"msg"`
		Data []struct {
			Bids [][]string `json:"bids"`
			Asks [][]string `json:"asks"`
		} `json:"data"`
	}
	for _, u := range []string{
		okxBase + "/api/v5/market/books-full?instId=" + inst + "&sz=5000",
		okxBase + "/api/v5/market/books?instId=" + inst + "&sz=400",
	} {
		raw.Data = nil
		if err = c.get(u, &raw); err == nil && raw.Code == "0" && len(raw.Data) > 0 &&
			len(raw.Data[0].Bids) > 0 && len(raw.Data[0].Asks) > 0 {
			break
		}
		if err == nil {
			err = fmt.Errorf("okx book %s: code %s %s", inst, raw.Code, raw.Msg)
		}
	}
	if err != nil {
		return nil, nil, err
	}
	conv := func(in [][]string) []BookLevel {
		out := make([]BookLevel, 0, len(in))
		for _, lv := range in {
			if len(lv) < 2 {
				continue
			}
			p, _ := strconv.ParseFloat(lv[0], 64)
			q, _ := strconv.ParseFloat(lv[1], 64)
			if p > 0 && q > 0 {
				out = append(out, BookLevel{p, q * ctVal})
			}
		}
		return out
	}
	return conv(raw.Data[0].Bids), conv(raw.Data[0].Asks), nil
}

// Prioritize 把這些幣排到快照佇列最前面(使用者正在看的幣先同步好)。
func (d *DepthBooks) Prioritize(coins []string) {
	want := map[string]bool{}
	for _, c := range coins {
		want[c] = true
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	front := make([]string, 0, len(d.queue))
	rest := make([]string, 0, len(d.queue))
	for _, c := range d.queue {
		if want[c] {
			front = append(front, c)
		} else {
			rest = append(rest, c)
		}
	}
	d.queue = append(front, rest...)
}

// Ready 回傳這個幣的訂單簿同步好了沒。
func (d *DepthBooks) Ready(coin string) bool {
	b := d.book(coin)
	if b == nil {
		return false
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.ready
}

// QueuePos 回傳這些幣在快照佇列裡的位置(0 = 下一個);不在佇列裡的不回。
func (d *DepthBooks) QueuePos(coins []string) map[string]int {
	want := map[string]bool{}
	for _, c := range coins {
		want[c] = true
	}
	out := map[string]int{}
	d.mu.RLock()
	defer d.mu.RUnlock()
	for i, c := range d.queue {
		if want[c] {
			out[c] = i
		}
	}
	return out
}
