package cache

import (
	"log"
	"math"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"datahunter/internal/exchange"
)

// walls.go — 掛單牆(管理員資訊頁)。
//
// 資料:幣安期貨 WebSocket 本地訂單簿(exchange.DepthBooks,前 200 幣,不吃 API 權重);
// 幣安看不遠的幣(多半是 BTC / ETH 這種掛單很密的)改用 OKX 的深訂單簿(免費公開 REST)。
//
// 做法:
//   - 每個幣把訂單簿按價格分段(每段約現價的 0.1%,取 1/2/5×10^k 的整數,價格小動不會換格),
//     每段加總成美元金額。
//   - 「一道牆」= 這一段的金額 ≥ 附近各段中位數的 N 倍,而且 ≥ 最低金額。N、最低金額、價格範圍
//     都是頁面上自己調,查詢時才套用。
//   - 每 10 秒掃一次,追蹤每段「比中位數大 2 倍以上」的掛單從什麼時候開始一直在(掛多久),
//     消失超過 30 秒才算結束;結束時看價格有沒有打到那一段,分成「被吃掉」或「撤掉」。
//   - 結束的牆留 24 小時給「回看」用(只在記憶體,重啟就沒了;只有上線之後的紀錄)。

const (
	wallMaxRange    = 10.0             // 頁面最多可選 ±10%
	wallTrackRange  = 5.0              // 追蹤用的中位數算 ±5% 內
	wallScanEvery   = 10 * time.Second // 多久掃一次
	wallGoneGrace   = 30 * time.Second // 消失超過這麼久才算結束(容忍短暫抽單又掛回)
	wallTrackMult   = 2.0              // 追蹤門檻:中位數的 2 倍(頁面最低可選 2 倍)
	wallTrackMinUSD = 5000.0           // 追蹤門檻:至少 5 千美元
	wallMinLife     = 20 * time.Second // 活不到 20 秒的不進回看紀錄(雜訊)
	wallHistKeep    = 24 * time.Hour
	wallHistMax     = 40000
	wallOKXMax      = 10 // 最多幾個幣用 OKX 補
	wallOKXEvery    = 15 * time.Second
	wallOKXFresh    = 60 * time.Second
	wallNarrowPct   = 3.0 // 幣安訂單簿任一邊看不到 ±3% 就改用 OKX 補
	wallHeatEvery   = time.Minute
	wallHeatKeep    = 4 * time.Hour
	wallSaveEvery   = 2 * time.Minute
	wallRestoreMax  = 15 * time.Minute // 存檔超過這麼久才重啟:還在的牆不接回(中間發生什麼不知道)
	wallRestoreWait = 40 * time.Minute // 重啟後等這麼久還沒同步到的幣,載回的牆才結束
)

type wallBucket struct {
	Idx   int64
	Lo    float64
	Hi    float64
	USD   float64
	TopPx float64 // 這一段裡金額最大的那個價位
}

type wallCoin struct {
	Src    string // binance / okx
	Mid    float64
	BestB  float64
	BestA  float64
	Step   float64
	BidCov float64 // 買單最遠看到現價下方幾 %
	AskCov float64 // 賣單最遠看到現價上方幾 %
	Bids   []wallBucket
	Asks   []wallBucket // 都由近到遠
	Ts     time.Time
}

type wallTrack struct {
	Coin    string
	Side    string // bid / ask
	Idx     int64
	Px      float64
	Lo, Hi  float64
	First   time.Time
	Last    time.Time
	MaxUSD  float64
	LastUSD float64
	MaxMult float64
	missAt  time.Time // 第一次沒看到的時間(零值 = 還在)
	crossed bool      // 第一次沒看到時,價格有沒有打到這一段
	End     string    // filled(價格打到後消失)/ pulled(價格沒到就消失)/ stopped(不再追蹤這個幣)/ restart(重啟期間消失)
	// Restored = 重啟前存檔載回來的、重啟後還沒再看到過。重啟後第一次掃到這個幣時:
	// 還在 → 接著算掛多久(First 不變);不在 → 標「重啟期間消失」結束。
	Restored bool
}

// heatCol 是熱力圖的一欄(每分鐘一欄):現價 + 這一刻比中位數大 2 倍以上的分段。
type heatCol struct {
	T   int64 // unix 秒
	Mid float64
	Idx []int32
	USD []float32
}

// heatRing 是一個幣最近 4 小時的熱力圖(分段大小換了就重來)。
type heatRing struct {
	Step float64
	Cols []heatCol
}

type okxBook struct {
	bids, asks []exchange.BookLevel
	ts         time.Time
}

type wallsEngine struct {
	depth *exchange.DepthBooks
	ex    *exchange.Client

	mu       sync.Mutex
	universe []string // 依成交額排序
	coins    map[string]*wallCoin
	steps    map[string]float64
	track    map[string]*wallTrack // coin|side|idx
	hist     []*wallTrack          // 已結束的牆(舊的在前)
	okx      map[string]okxBook
	okxWant  []string
	okxErr   string
	ctVal    map[string]float64
	lastScan time.Time

	heat      map[string]*heatRing
	lastHeat  time.Time
	restoreAt time.Time // 從存檔載回的時間(零值 = 沒載回)
	statePath string
}

// StartWalls 啟動掛單牆:幣安 WS 訂單簿 + 每 10 秒掃描 + OKX 補深度。main.go 呼叫一次。
func (s *Store) StartWalls() {
	if s.walls != nil || s.ex == nil {
		return
	}
	e := &wallsEngine{
		depth: exchange.NewDepthBooks(s.ex), ex: s.ex,
		coins: map[string]*wallCoin{}, steps: map[string]float64{},
		track: map[string]*wallTrack{}, okx: map[string]okxBook{}, heat: map[string]*heatRing{},
		statePath: wallStatePath(),
	}
	e.loadState(time.Now())
	s.walls = e
	e.depth.Start()
	go func() { // 幣池:有資料前每分鐘試一次,之後每小時更新(成交額前 200)
		for {
			u := s.wideUniverse()
			if len(u) > radarPoolMax {
				u = u[:radarPoolMax]
			}
			wait := time.Minute
			if len(u) > 0 {
				e.mu.Lock()
				e.universe = append([]string(nil), u...)
				e.mu.Unlock()
				e.depth.SetCoins(u)
				wait = time.Hour
			}
			time.Sleep(wait)
		}
	}()
	go func() {
		t := time.NewTicker(wallScanEvery)
		for range t.C {
			e.scan(time.Now())
		}
	}()
	go e.okxLoop()
	go func() { // 每 2 分鐘存檔一次(回看紀錄、還在的牆、熱力圖),重啟後接回來
		t := time.NewTicker(wallSaveEvery)
		for range t.C {
			e.saveState()
		}
	}()
}

// niceStep 回傳約 mid × 0.1% 的「整數」分段大小(1/2/5 × 10^k)。
func niceStep(mid float64) float64 {
	if mid <= 0 {
		return 0
	}
	raw := mid * 0.001
	exp := math.Pow(10, math.Floor(math.Log10(raw)))
	best, bd := exp, math.Inf(1)
	for _, m := range []float64{1, 2, 5, 10} {
		if d := math.Abs(math.Log(m * exp / raw)); d < bd {
			best, bd = m*exp, d
		}
	}
	return best
}

// stepFor 沿用這個幣上次的分段,現價漂移太多(分段變成 <0.04% 或 >0.25% 的價格)才換。
func (e *wallsEngine) stepFor(coin string, mid float64) float64 {
	st := e.steps[coin]
	if st > 0 {
		if r := st / mid; r >= 0.0004 && r <= 0.0025 {
			return st
		}
	}
	st = niceStep(mid)
	e.steps[coin] = st
	return st
}

// bucketize 把一邊的訂單簿(由近到遠)分段加總成美元,只算現價 ±maxPct 以內。回傳由近到遠。
func bucketize(levels []exchange.BookLevel, step, mid, maxPct float64) []wallBucket {
	if step <= 0 || mid <= 0 {
		return nil
	}
	var out []wallBucket
	idxOf := map[int64]int{}
	top := map[int64]float64{}
	for _, lv := range levels {
		if math.Abs(lv.Px-mid)/mid*100 > maxPct {
			break // 由近到遠,超過範圍後面都不用看
		}
		idx := int64(math.Floor(lv.Px/step + 1e-9))
		usd := lv.Px * lv.Qty
		i, ok := idxOf[idx]
		if !ok {
			i = len(out)
			idxOf[idx] = i
			lo := float64(idx) * step
			out = append(out, wallBucket{Idx: idx, Lo: lo, Hi: lo + step})
		}
		out[i].USD += usd
		if usd > top[idx] {
			top[idx] = usd
			out[i].TopPx = lv.Px
		}
	}
	return out
}

// wallMedian 是 ±pct 以內、兩邊所有非空分段金額的中位數(「附近一般掛多少」)。
func wallMedian(c *wallCoin, pct float64) float64 {
	var v []float64
	for _, side := range [][]wallBucket{c.Bids, c.Asks} {
		for _, b := range side {
			if bucketDist(b, c.Mid) <= pct && b.USD > 0 {
				v = append(v, b.USD)
			}
		}
	}
	if len(v) == 0 {
		return 0
	}
	sort.Float64s(v)
	if n := len(v); n%2 == 1 {
		return v[n/2]
	} else {
		return (v[n/2-1] + v[n/2]) / 2
	}
}

// bucketDist 是這一段離現價幾 %(用段裡最大的那個價位)。
func bucketDist(b wallBucket, mid float64) float64 {
	px := b.TopPx
	if px == 0 {
		px = (b.Lo + b.Hi) / 2
	}
	return math.Abs(px-mid) / mid * 100
}

// buildWallCoin 把一個訂單簿(買由高到低、賣由低到高)整理成分段。
func (e *wallsEngine) buildWallCoin(coin, src string, bids, asks []exchange.BookLevel, now time.Time) *wallCoin {
	if len(bids) == 0 || len(asks) == 0 || bids[0].Px <= 0 || asks[0].Px <= bids[0].Px {
		return nil
	}
	mid := (bids[0].Px + asks[0].Px) / 2
	st := e.stepFor(coin, mid)
	return &wallCoin{
		Src: src, Mid: mid, BestB: bids[0].Px, BestA: asks[0].Px, Step: st, Ts: now,
		BidCov: (mid - bids[len(bids)-1].Px) / mid * 100,
		AskCov: (asks[len(asks)-1].Px - mid) / mid * 100,
		Bids:   bucketize(bids, st, mid, wallMaxRange),
		Asks:   bucketize(asks, st, mid, wallMaxRange),
	}
}

func wallKey(coin, side string, idx int64) string {
	return coin + "|" + side + "|" + strconv.FormatInt(idx, 10)
}

// scan 每 10 秒跑一次:更新每個幣的分段 + 追蹤牆的開始 / 結束。
func (e *wallsEngine) scan(now time.Time) {
	e.mu.Lock()
	univ := append([]string(nil), e.universe...)
	e.mu.Unlock()
	built := map[string]*wallCoin{}
	var narrow []string
	for _, coin := range univ {
		bids, asks, ok := e.depth.Book(coin)
		var bc *wallCoin
		e.mu.Lock()
		if ok {
			bc = e.buildWallCoin(coin, "binance", bids, asks, now)
		}
		if bc != nil && math.Min(bc.BidCov, bc.AskCov) < wallNarrowPct {
			narrow = append(narrow, coin)
		}
		if ob, has := e.okx[coin]; has && now.Sub(ob.ts) < wallOKXFresh {
			if oc := e.buildWallCoin(coin, "okx", ob.bids, ob.asks, now); oc != nil &&
				(bc == nil || math.Min(oc.BidCov, oc.AskCov) > math.Min(bc.BidCov, bc.AskCov)) {
				bc = oc
			}
		}
		e.mu.Unlock()
		if bc != nil {
			built[coin] = bc
		}
	}
	if len(narrow) > wallOKXMax {
		narrow = narrow[:wallOKXMax]
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	e.okxWant = narrow
	for coin, c := range built {
		e.coins[coin] = c
		e.trackCoin(coin, c, now)
	}
	// 不在幣池、或訂單簿 5 分鐘沒更新的幣:結束它的追蹤(標「不再追蹤」)
	inUniv := map[string]bool{}
	for _, c := range univ {
		inUniv[c] = true
	}
	for coin, c := range e.coins {
		if !inUniv[coin] || now.Sub(c.Ts) > 5*time.Minute {
			delete(e.coins, coin)
		}
	}
	for k, t := range e.track {
		if _, live := e.coins[t.Coin]; !live {
			if t.Restored && now.Sub(e.restoreAt) < wallRestoreWait {
				continue // 重啟後這個幣的訂單簿還沒同步好,先等
			}
			t.End = "stopped"
			if t.Restored {
				t.End = "restart"
			}
			e.finish(k, t)
		}
	}
	if now.Sub(e.lastHeat) >= wallHeatEvery {
		e.lastHeat = now
		for coin, c := range built {
			e.recordHeat(coin, c, now)
		}
	}
	// 回看紀錄只留 24 小時
	cut := 0
	for cut < len(e.hist) && (now.Sub(e.hist[cut].Last) > wallHistKeep || len(e.hist)-cut > wallHistMax) {
		cut++
	}
	if cut > 0 {
		e.hist = append([]*wallTrack(nil), e.hist[cut:]...)
	}
	e.lastScan = now
}

// trackCoin 更新一個幣的牆追蹤。呼叫時持有 e.mu。
func (e *wallsEngine) trackCoin(coin string, c *wallCoin, now time.Time) {
	med := wallMedian(c, wallTrackRange)
	if med <= 0 {
		return
	}
	floor := math.Max(med*wallTrackMult, wallTrackMinUSD)
	seen := map[string]bool{}
	for _, side := range []string{"bid", "ask"} {
		bs := c.Bids
		if side == "ask" {
			bs = c.Asks
		}
		for _, b := range bs {
			if b.USD < floor {
				continue
			}
			k := wallKey(coin, side, b.Idx)
			seen[k] = true
			t := e.track[k]
			if t == nil {
				t = &wallTrack{Coin: coin, Side: side, Idx: b.Idx, Lo: b.Lo, Hi: b.Hi, First: now}
				e.track[k] = t
			}
			t.Last, t.missAt, t.Px, t.LastUSD, t.Restored = now, time.Time{}, b.TopPx, b.USD, false
			t.MaxUSD = math.Max(t.MaxUSD, b.USD)
			t.MaxMult = math.Max(t.MaxMult, b.USD/med)
		}
	}
	for k, t := range e.track {
		if t.Coin != coin || seen[k] {
			continue
		}
		if math.Abs((t.Hi-t.Lo)-c.Step) > c.Step*1e-6 { // 現價漂移太多換了分段:舊的格子對不上,直接結束
			t.End = "stopped"
			e.finish(k, t)
			continue
		}
		if t.Restored { // 重啟後第一次掃到這個幣,牆已經不在了:不知道是被吃還是撤
			t.End = "restart"
			e.finish(k, t)
			continue
		}
		if t.missAt.IsZero() {
			t.missAt = now
			// 價格已經走到這一段(買牆:最高買價 ≤ 段的上緣;賣牆:最低賣價 ≥ 段的下緣)→ 被吃掉
			if t.Side == "bid" {
				t.crossed = c.BestB <= t.Hi
			} else {
				t.crossed = c.BestA >= t.Lo
			}
		}
		if now.Sub(t.missAt) >= wallGoneGrace {
			t.End = "pulled"
			if t.crossed {
				t.End = "filled"
			}
			e.finish(k, t)
		}
	}
}

// finish 把一道牆從追蹤移到回看紀錄。呼叫時持有 e.mu。
func (e *wallsEngine) finish(k string, t *wallTrack) {
	delete(e.track, k)
	if t.Last.Sub(t.First) >= wallMinLife {
		e.hist = append(e.hist, t)
	}
}

// okxLoop 每 15 秒抓需要補深度的幣的 OKX 訂單簿。
func (e *wallsEngine) okxLoop() {
	t := time.NewTicker(wallOKXEvery)
	var ctAt time.Time
	for range t.C {
		if e.ctVal == nil || time.Since(ctAt) > 24*time.Hour {
			if m, err := e.ex.OKXContractVal(); err == nil && len(m) > 0 {
				e.mu.Lock()
				e.ctVal = m
				e.mu.Unlock()
				ctAt = time.Now()
			} else if e.ctVal == nil {
				continue
			}
		}
		e.mu.Lock()
		want := append([]string(nil), e.okxWant...)
		ct := e.ctVal
		e.mu.Unlock()
		var errs []string
		for _, coin := range want {
			cv := ct[coin]
			if cv <= 0 {
				continue
			}
			bids, asks, err := e.ex.OKXBookFull(coin, cv)
			e.mu.Lock()
			if err == nil {
				e.okx[coin] = okxBook{bids, asks, time.Now()}
			} else {
				errs = append(errs, coin)
			}
			e.mu.Unlock()
			time.Sleep(300 * time.Millisecond) // OKX 限 10 次 / 2 秒,放慢一點
		}
		e.mu.Lock()
		if len(errs) > 0 {
			e.okxErr = strings.Join(errs, ",")
			log.Printf("⚠️ 掛單牆:OKX 訂單簿抓不到 %s", e.okxErr)
		} else {
			e.okxErr = ""
		}
		e.mu.Unlock()
	}
}

// ---------- 查詢 ----------

// WallQuery 是頁面上可以調的設定。
type WallQuery struct {
	Range  float64 // 價格範圍 ±%
	Mult   float64 // 中位數的幾倍才算牆
	MinUSD float64 // 最低金額
	MinAge int     // 至少掛幾秒
	Top    int     // 每邊顯示幾道
	N      int     // 看成交額前幾名
	Sort   string  // size(牆的大小)/ near(離現價多近)
	Coin   string  // 只看某幾個幣(逗號分隔,可空)
}

func (q *WallQuery) norm() {
	if q.Range <= 0 {
		q.Range = 5
	}
	q.Range = math.Min(q.Range, wallMaxRange)
	if q.Mult < wallTrackMult {
		q.Mult = 5
	}
	if q.MinUSD < 0 {
		q.MinUSD = 0
	}
	if q.MinAge < 0 {
		q.MinAge = 0
	}
	if q.Top <= 0 || q.Top > 10 {
		q.Top = 3
	}
	if q.N <= 0 || q.N > radarPoolMax {
		q.N = radarPoolMax
	}
	if q.Sort != "near" {
		q.Sort = "size"
	}
}

type WallItem struct {
	Px     float64 `json:"px"`
	Lo     float64 `json:"lo"`
	Hi     float64 `json:"hi"`
	USD    float64 `json:"usd"`
	Mult   float64 `json:"mult"`
	Dist   float64 `json:"dist"`    // 離現價 %
	AgeS   int64   `json:"age_s"`   // 已經掛了幾秒(-1 = 沒在追蹤)
	MaxUSD float64 `json:"max_usd"` // 這段時間最大曾到多少
}

type WallRow struct {
	Coin    string     `json:"coin"`
	Rank    int        `json:"rank"` // 成交額第幾名
	Src     string     `json:"src"`
	Mid     float64    `json:"mid"`
	BidCov  float64    `json:"bid_cov"`
	AskCov  float64    `json:"ask_cov"`
	BidUSD  float64    `json:"bid_usd"` // 範圍內買單總額
	AskUSD  float64    `json:"ask_usd"`
	Median  float64    `json:"median"`
	Bids    []WallItem `json:"bids"`
	Asks    []WallItem `json:"asks"`
	Biggest float64    `json:"biggest"`
	Near    float64    `json:"near"` // 最近一道牆離現價 %(-1 = 沒有牆)
}

type WallResp struct {
	Depth    exchange.DepthStatus `json:"depth"`
	OKX      []string             `json:"okx"`     // 這些幣用 OKX 補深度
	OKXErr   string               `json:"okx_err"` // 上一輪抓不到的幣
	LastScan int64                `json:"last_scan"`
	Universe int                  `json:"universe"`
	Rows     []WallRow            `json:"rows"`
	Started  bool                 `json:"started"`
}

// Walls 依頁面設定回傳每個幣目前的牆。
func (s *Store) Walls(q WallQuery) WallResp {
	e := s.walls
	if e == nil {
		return WallResp{}
	}
	q.norm()
	resp := WallResp{Depth: e.depth.Status(), Started: true, Rows: []WallRow{}}
	want := map[string]bool{}
	for _, c := range strings.Split(strings.ToUpper(q.Coin), ",") {
		if c = strings.TrimSpace(c); c != "" {
			want[c] = true
		}
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	resp.OKX, resp.OKXErr, resp.Universe = append([]string{}, e.okxWant...), e.okxErr, len(e.universe)
	if !e.lastScan.IsZero() {
		resp.LastScan = e.lastScan.UnixMilli()
	}
	for i, coin := range e.universe {
		if i >= q.N && len(want) == 0 {
			break
		}
		if len(want) > 0 && !want[coin] {
			continue
		}
		c := e.coins[coin]
		if c == nil {
			continue
		}
		resp.Rows = append(resp.Rows, e.row(coin, i+1, c, q, c.Ts)) // 掛多久算到這個幣最後一次掃描
	}
	sort.SliceStable(resp.Rows, func(i, j int) bool {
		a, b := resp.Rows[i], resp.Rows[j]
		if (a.Near < 0) != (b.Near < 0) {
			return a.Near >= 0 // 有牆的排前面
		}
		if q.Sort == "near" {
			return a.Near < b.Near
		}
		return a.Biggest > b.Biggest
	})
	return resp
}

// row 依設定挑出一個幣的牆。呼叫時持有 e.mu。
func (e *wallsEngine) row(coin string, rank int, c *wallCoin, q WallQuery, now time.Time) WallRow {
	med := wallMedian(c, q.Range)
	r := WallRow{Coin: coin, Rank: rank, Src: c.Src, Mid: c.Mid, BidCov: c.BidCov, AskCov: c.AskCov, Median: med, Near: -1}
	pick := func(side string, bs []wallBucket) []WallItem {
		out := []WallItem{} // 沒有牆也回空陣列,不要回 null(前端會讀 .length)
		for _, b := range bs {
			d := bucketDist(b, c.Mid)
			if d > q.Range {
				break
			}
			if side == "bid" {
				r.BidUSD += b.USD
			} else {
				r.AskUSD += b.USD
			}
			if med <= 0 || b.USD < med*q.Mult || b.USD < q.MinUSD {
				continue
			}
			it := WallItem{Px: b.TopPx, Lo: b.Lo, Hi: b.Hi, USD: b.USD, Mult: b.USD / med, Dist: d, AgeS: -1, MaxUSD: b.USD}
			if t := e.track[wallKey(coin, side, b.Idx)]; t != nil {
				it.AgeS = int64(now.Sub(t.First).Seconds())
				it.MaxUSD = math.Max(t.MaxUSD, b.USD)
			}
			if q.MinAge > 0 && it.AgeS < int64(q.MinAge) {
				continue
			}
			out = append(out, it)
		}
		sort.Slice(out, func(i, j int) bool { return out[i].USD > out[j].USD })
		if len(out) > q.Top {
			out = out[:q.Top]
		}
		for _, it := range out {
			r.Biggest = math.Max(r.Biggest, it.USD)
			if r.Near < 0 || it.Dist < r.Near {
				r.Near = it.Dist
			}
		}
		sort.Slice(out, func(i, j int) bool { return out[i].Dist < out[j].Dist }) // 顯示由近到遠
		return out
	}
	r.Bids = pick("bid", c.Bids)
	r.Asks = pick("ask", c.Asks)
	return r
}

// WallHist 是回看紀錄的一筆。
type WallHist struct {
	Coin    string  `json:"coin"`
	Side    string  `json:"side"`
	Px      float64 `json:"px"`
	Lo      float64 `json:"lo"`
	Hi      float64 `json:"hi"`
	First   int64   `json:"first"`
	Last    int64   `json:"last"`
	DurS    int64   `json:"dur_s"`
	MaxUSD  float64 `json:"max_usd"`
	MaxMult float64 `json:"max_mult"`
	Status  string  `json:"status"` // live / filled / pulled / stopped
}

// WallHistory 回傳過去 win 內出現過的牆(還在的 + 已結束的)。coin 空 = 全部幣,依最大金額排序、最多 300 筆。
func (s *Store) WallHistory(coin string, win time.Duration, mult, minUSD float64, minAge int) []WallHist {
	e := s.walls
	if e == nil {
		return []WallHist{}
	}
	if win <= 0 || win > wallHistKeep {
		win = 4 * time.Hour
	}
	if mult < wallTrackMult {
		mult = 5
	}
	coin = strings.ToUpper(strings.TrimSpace(coin))
	out := []WallHist{}
	e.mu.Lock()
	now := e.lastScan // 以最後一次掃描為準(還在的牆算到那時)
	if now.IsZero() {
		now = time.Now()
	}
	since := now.Add(-win)
	add := func(t *wallTrack, status string) {
		if (coin != "" && t.Coin != coin) || t.Last.Before(since) || t.MaxMult < mult || t.MaxUSD < minUSD {
			return
		}
		end := t.Last
		dur := int64(end.Sub(t.First).Seconds())
		if dur < int64(minAge) {
			return
		}
		out = append(out, WallHist{Coin: t.Coin, Side: t.Side, Px: t.Px, Lo: t.Lo, Hi: t.Hi,
			First: t.First.UnixMilli(), Last: end.UnixMilli(), DurS: dur, MaxUSD: t.MaxUSD, MaxMult: t.MaxMult, Status: status})
	}
	for _, t := range e.track {
		add(t, "live")
	}
	for _, t := range e.hist {
		add(t, t.End)
	}
	e.mu.Unlock()
	if coin == "" {
		sort.Slice(out, func(i, j int) bool { return out[i].MaxUSD > out[j].MaxUSD })
		if len(out) > 300 {
			out = out[:300]
		}
	} else {
		sort.Slice(out, func(i, j int) bool { return out[i].First > out[j].First })
	}
	return out
}
