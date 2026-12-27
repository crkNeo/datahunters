package cache

import (
	"encoding/json"
	"fmt"
	"log"
	"time"

	"datahunter/internal/exchange"
)

// volbrk.go — 波動率突破(只做多版)。規則照回測程式碼:
//
//	每天一輪,以 UTC 日為準(台北早上 8:00 換日)
//	兩條線   上緣 = 今日開盤 + 0.5 × 前一日振幅(高 − 低);下緣 = 今日開盤 − 0.5 × 前一日振幅
//	趨勢過濾 前一日收盤 > 20 日均線(用到前一日為止的收盤)才做多,否則今天不做
//	進場     用 1h K 判斷:碰到上緣就以上緣買進(那根開盤就在上緣之上 → 以開盤價成交);每天最多一筆
//	         同一根 1h 同時碰到上緣和下緣(方向不明)、或先碰到下緣 → 今天不再交易
//	出場     UTC 換日那一刻(當日收盤價)平倉,不留倉過夜;沒有停損、沒有止盈
//
// 另外記「最大獲利」和它出現的時間(高點時間),以及「最大回撤」(進場後到平倉前最不利的位置):進場那一小時用 1m K 只看碰到上緣之後的部分
// (那根 1h 的低點可能發生在買進之前),之後用每根 1h 的低點,盤中再用即時價補。
//
// 實作:每小時收盤後,拿今天已收的 1h K 從頭重播一次,決定今天是「還在等 / 已成交 / 不做了」——
// 結果只由 K 線決定,停機期間觸價的開機後照樣補進場。還在等的幣在頁面上顯示成「待觸發」
// (觸發價 = 上緣,只放記憶體、每小時重算,不寫 DB)。觀察用,observeOnlyBooks 保證不會跟實單。
//
// v1(volbrk)2026-12-27 停用:幣池是「當下」成交額前 200、進場又從當天第一根重播,所以先暴漲才擠進前 200 的幣
// 會被補記成幾小時前用低價買進(11/04~12/26 這種 90 筆 +815%,其餘真的買得到的 751 筆 −469%)。
// v2(volbrkv2)= 同樣的進場 / 換日平倉,差別:幣池在換日時固定(vbPool)、碰到 +20% 止盈。
const (
	vbK      = 0.5 // 上 / 下緣 = 開盤 ± 0.5 × 前一日振幅
	vbMA     = 20  // 趨勢過濾:20 日均線
	vbDayMs  = 86400_000
	vbDailyN = 25
	vbTPPct  = 20.0 // v2:止盈 %

	vbPoolKey  = "volbrkv2_pool" // site_config:今天固定的幣池(重啟後接回)
	vbPoolLate = 10 * 60_000     // 換日後這麼久之內固定的幣池,當天所有觸價都算
)

func (s *Store) newVolBrkBook() *microBook {
	b := &microBook{name: "volbrk", tf: "1d", barSec: 86400, klimit: vbDailyN, keep: 500, wideMark: true}
	b.universe = s.wideUniverse
	return b
}

func (s *Store) newVolBrkV2Book() *microBook {
	b := s.newVolBrkBook()
	b.name = "volbrkv2"
	b.universe = func() []string {
		if len(s.e2Universe()) == 0 { // 剛開機、成交額排名還沒抓到:不能拿備援清單當今天的幣池
			return nil
		}
		return s.wideUniverse()
	}
	return b
}

// vbRunner 是一本波動突破(v1 已停用,只管持倉到換日)。
type vbRunner struct {
	b       *microBook
	eng     *hourEngine
	retired bool
}

func (s *Store) vbRunners() []vbRunner {
	var out []vbRunner
	if s.volBrkBook != nil && s.vbEng != nil {
		out = append(out, vbRunner{s.volBrkBook, s.vbEng, true})
	}
	if s.volBrkV2Book != nil && s.vbEng2 != nil {
		out = append(out, vbRunner{s.volBrkV2Book, s.vbEng2, false})
	}
	return out
}

// vbDayPool 是某一天固定的幣池。From:這個時間(含)之後才碰到上緣的才算進場。
type vbDayPool struct {
	Day   int64    `json:"day"`
	From  int64    `json:"from"`
	Coins []string `json:"coins"`
}

// vbPool 回今天的幣池:換日後第一次呼叫時固定下來,當天不再加新幣,並存進 site_config(重啟後接回同一份)。
// 換日時伺服器沒開、太晚才固定 → 只收「下一個整點之後」才碰到上緣的(之前就噴的幣是因為噴了才進前 200,不能補記)。
func (s *Store) vbPool(b *microBook, now time.Time) vbDayPool {
	ms := now.UnixMilli()
	day := ms / vbDayMs * vbDayMs
	if s.vbDay.Day != day && s.db != nil {
		var p vbDayPool
		if json.Unmarshal([]byte(s.db.getConfig(vbPoolKey)), &p) == nil && p.Day == day {
			s.vbDay = p
		}
	}
	if s.vbDay.Day != day {
		coins := b.universe()
		if len(coins) == 0 {
			return vbDayPool{Day: day}
		}
		from := day
		if ms-day > vbPoolLate {
			from = (ms/dcBarMs + 1) * dcBarMs
		}
		s.vbDay = vbDayPool{Day: day, From: from, Coins: append([]string(nil), coins...)}
		if s.db != nil {
			if j, err := json.Marshal(s.vbDay); err == nil {
				s.db.setConfig(vbPoolKey, string(j))
			}
		}
		log.Printf("策略[%s] 今天的幣池固定 %d 個幣,%s UTC 之後觸價才算", b.name, len(coins), time.UnixMilli(from).UTC().Format("01-02 15:04"))
	}
	return s.vbDay
}

// vbTPHit 找進場那根(含)之後、換日之前第一根碰到止盈的 1h K。進場那根的高點一定在碰到上緣之後。
// 成交價 = 止盈價(後面的 K 開盤就跳空在止盈之上 → 開盤價)。沒有止盈(v1)→ hit=false。
func vbTPHit(tr *PaperTrade, bars []exchange.Candle) (px float64, i int, hit bool) {
	open := tr.OpenTime.UnixMilli()
	end := open/vbDayMs*vbDayMs + vbDayMs
	for i, c := range bars {
		if tr.TP <= 0 || c.Ts < open || c.Ts >= end || c.High < tr.TP {
			continue
		}
		if c.Ts > open {
			return max(tr.TP, c.Open), i, true
		}
		return tr.TP, i, true
	}
	return 0, 0, false
}

// vbSettle 用那天的 1h K 更新最大獲利 / 回撤,碰到止盈就平倉。回傳有沒有平倉。
func vbSettle(tr *PaperTrade, bars []exchange.Candle) bool {
	px, i, hit := vbTPHit(tr, bars)
	if !hit {
		vbMaxGain(tr, bars)
		vbMaxDD(tr, bars)
		return false
	}
	vbMaxGain(tr, bars[:i+1])
	vbMaxDD(tr, bars[:i]) // 止盈那根的低點可能在出場之後,不算
	closeTrade(tr, roundPx(px), "tp", time.UnixMilli(bars[i].Ts+dcBarMs).UTC())
	return true
}

// vbPlan 是某一天的兩條線。
type vbPlan struct {
	Day          int64 // UTC 日開始(ms)
	Upper, Lower float64
}

// vbPlanOf 由日 K 算出 day 這天的兩條線。ready=false:今天的日 K 還沒生成 / 天數不夠(之後再試);
// trend=false:前一日收盤沒站上 20 日均線,今天不做多。
func vbPlanOf(daily []exchange.Candle, day int64) (p vbPlan, trend, ready bool) {
	d := -1
	for i, c := range daily {
		if c.Ts == day {
			d = i
		}
	}
	if d < vbMA {
		return p, false, false
	}
	prev := daily[d-1]
	sma := 0.0
	for _, c := range daily[d-vbMA : d] {
		sma += c.Close
	}
	sma /= vbMA
	rng := prev.High - prev.Low
	o := daily[d].Open
	p = vbPlan{Day: day, Upper: o + vbK*rng, Lower: o - vbK*rng}
	return p, prev.Close > sma, true
}

const (
	vbWait   = iota // 還沒碰到任何一條線
	vbFilled        // 碰到上緣,已成交
	vbDead          // 同一根碰到兩條線 / 先碰下緣 → 今天不做
)

// vbReplay 拿 day 這天已收的 1h K 依序重播。成交價 = 上緣(那根開盤就在上緣之上 → 開盤價),at = 那根的開盤時間。
func vbReplay(hours []exchange.Candle, p vbPlan) (state int, px float64, at int64) {
	for _, c := range hours {
		if c.Ts < p.Day || c.Ts >= p.Day+vbDayMs {
			continue
		}
		up, down := c.High >= p.Upper, c.Low <= p.Lower
		switch {
		case up && down, down:
			return vbDead, 0, c.Ts
		case up:
			return vbFilled, max(p.Upper, c.Open), c.Ts
		}
	}
	return vbWait, 0, 0
}

// vbDayClose 找 day 那天的收盤價:日 K 有就用日 K,不然用那天最後一根 1h 的收盤。
func vbDayClose(daily, hours []exchange.Candle, day int64) (float64, bool) {
	for _, c := range daily {
		if c.Ts == day && c.Close > 0 {
			return c.Close, true
		}
	}
	for _, c := range hours {
		if c.Ts == day+vbDayMs-dcBarMs && c.Close > 0 {
			return c.Close, true
		}
	}
	return 0, false
}

type vbFill struct {
	tr    *PaperTrade
	upper float64
}

// vbMaxGain 用進場那一小時(含)到換日前的 1h 高點更新最大獲利和它出現的時間(那根的開盤時間),只會往上調。
// 進場那一小時也算:那根的高點一定在碰到上緣之後(碰到之前價格都在上緣之下)。
func vbMaxGain(tr *PaperTrade, bars []exchange.Candle) {
	open := tr.OpenTime.UnixMilli()
	end := open/vbDayMs*vbDayMs + vbDayMs
	for _, c := range bars {
		if c.Ts < open || c.Ts >= end {
			continue
		}
		if g := r2(pnl(tr.Dir, tr.Entry, c.High)); g > tr.MaxGain {
			tr.MaxGain, tr.PeakMs = g, c.Ts
		}
	}
}

// vbMaxDD 用進場那一小時「之後」的 1h 低點更新最大回撤(只會往下調)。進場那一小時的低點可能發生在
// 碰到上緣之前,不算,另外用 vbFillDD 的 1m K 補。
func vbMaxDD(tr *PaperTrade, bars []exchange.Candle) {
	open := tr.OpenTime.UnixMilli()
	end := open/vbDayMs*vbDayMs + vbDayMs // 換日平倉的時刻
	for _, c := range bars {
		if c.Ts < open+dcBarMs || c.Ts >= end {
			continue // 只看進場那一小時之後、換日之前的 K
		}
		if g := r2(pnl(tr.Dir, tr.Entry, c.Low)); g < tr.MaxDD {
			tr.MaxDD = g
		}
	}
}

// vbFillDD 抓進場那一小時的 1m K,算「碰到上緣之後」最低跌到哪(相對進場價 %,≤ 0)。
func (s *Store) vbFillDD(coin string, barTs int64, upper, entry float64) (float64, bool) {
	if s.ex == nil {
		return 0, false
	}
	ms, err := s.ex.BinanceKlinesRange(coin+"USDT", "1m", barTs, barTs+dcBarMs-1, 60)
	if err != nil || len(ms) == 0 {
		return 0, false
	}
	return fillDD(ms, upper, entry), true
}

// fillDD:ms 是進場那一小時的 1m K。碰到上緣那一分鐘只算收盤(低點可能在碰到之前),之後每分鐘算低點;
// 那一分鐘開盤就在上緣之上(跳空成交)→ 整分鐘都在成交之後,低點也算。
func fillDD(ms []exchange.Candle, upper, entry float64) float64 {
	dd, touched := 0.0, false
	for _, m := range ms {
		switch {
		case touched:
			dd = min(dd, pnl("long", entry, m.Low))
		case m.Open >= upper:
			touched = true
			dd = min(dd, pnl("long", entry, m.Low))
		case m.High >= upper:
			touched = true
			dd = min(dd, pnl("long", entry, m.Close))
		}
	}
	return r2(dd)
}

// volBrkCoins 回這一小時要處理的幣:今天的幣池 + 持倉幣(停用的那本 pool 是空的,只剩持倉)。
func volBrkCoins(b *microBook, pool []string) []string {
	coins := append([]string(nil), pool...)
	seen := map[string]bool{}
	for _, c := range coins {
		seen[c] = true
	}
	b.mu.Lock()
	for _, tr := range b.trades {
		if tr.Status == "open" && !seen[tr.Coin] { // 掉出宇宙的持倉幣也要收盤平倉
			seen[tr.Coin] = true
			coins = append(coins, tr.Coin)
		}
	}
	b.mu.Unlock()
	return coins
}

// VolBrkTick 每分鐘由 main 呼叫:整點收盤後處理換日平倉、今天的觸價進場與待觸發計畫。
func (s *Store) VolBrkTick() {
	for _, r := range s.vbRunners() {
		s.vbTick(r)
	}
}

func (s *Store) vbTick(r vbRunner) {
	b := r.b
	now := time.Now().UTC()
	var pool vbDayPool
	if !r.retired {
		pool = s.vbPool(b, now)
	}
	inPool := map[string]bool{}
	for _, c := range pool.Coins {
		inPool[c] = true
	}
	coins := r.eng.due(now, func() []string { return volBrkCoins(b, pool.Coins) })
	day := now.UnixMilli() / vbDayMs * vbDayMs
	enabled := s.StrategyEnabled(b.strat()) && !r.retired
	opened, closedN := 0, 0
	for _, coin := range coins {
		hours, _, ok := s.hourBars(coin, now)
		if !ok {
			continue
		}
		v, err := s.candleCache.get(fmt.Sprintf("%s|1d|%d", coin, vbDailyN), func() (any, error) {
			return s.ex.BinanceKlines(coin+"USDT", "1d", vbDailyN)
		})
		if err != nil {
			continue
		}
		daily := v.([]exchange.Candle)
		plan, trend, ready := vbPlanOf(daily, day)

		var exits, entries, dirty []*PaperTrade
		var fills []vbFill
		b.mu.Lock()
		kept := b.trades[:0]
		for _, tr := range b.trades {
			if tr.Coin == coin && tr.Status == "pending" {
				continue // 待觸發計畫每小時重算
			}
			if tr.Coin == coin && tr.Status == "open" {
				d := tr.OpenTime.UnixMilli() / vbDayMs * vbDayMs
				var dayBars []exchange.Candle
				for _, c := range hours {
					if c.Ts >= d && c.Ts < d+vbDayMs {
						dayBars = append(dayBars, c)
					}
				}
				if vbSettle(tr, dayBars) { // 先看有沒有碰到止盈(盤中即時價漏掉的)
					exits = append(exits, tr)
				} else if d < day { // 換日了 → 用那天的收盤價平倉
					if px, ok := vbDayClose(daily, hours, d); ok {
						closeTrade(tr, roundPx(px), "eod", time.UnixMilli(d+vbDayMs).UTC())
						exits = append(exits, tr)
					}
				} else {
					dirty = append(dirty, tr) // 最大獲利 / 回撤每小時存一次(盤中即時價更新的也一起存)
				}
			}
			kept = append(kept, tr)
		}
		b.trades = kept
		if ready && trend && enabled && inPool[coin] {
			id := fmt.Sprintf("%s|%s|%d", b.name, coin, day)
			exists := false
			for _, tr := range b.trades {
				if tr.ID == id {
					exists = true
					break
				}
			}
			if !exists {
				state, px, at := vbReplay(hours, plan)
				if state == vbFilled && at < pool.From {
					state = vbDead // 幣池固定之前就觸價 → 當時還不知道要看這個幣,不補記
				}
				switch state {
				case vbFilled:
					tr := &PaperTrade{ID: id, Coin: coin, Dir: "long", Entry: roundPx(px), Cur: roundPx(px),
						TP: roundPx(px * (1 + vbTPPct/100)), Status: "open", OpenTime: time.UnixMilli(at).UTC()}
					if vbSettle(tr, hours) {
						exits = append(exits, tr)
					}
					b.trades = append(b.trades, tr)
					entries = append(entries, tr)
					fills = append(fills, vbFill{tr, plan.Upper})
				case vbWait:
					cur := plan.Upper
					if n := len(hours); n > 0 {
						cur = hours[n-1].Close
					}
					b.trades = append(b.trades, &PaperTrade{ID: id + "|plan", Coin: coin, Dir: "long",
						Entry: roundPx(plan.Upper), Cur: roundPx(cur), Status: "pending", OpenTime: time.UnixMilli(day).UTC()})
				}
			}
		}
		if len(exits) > 0 {
			microTrim(b)
		}
		b.mu.Unlock()
		for _, f := range fills { // 進場那一小時的回撤要抓 1m K,放在鎖外
			if dd, ok := s.vbFillDD(coin, f.tr.OpenTime.UnixMilli(), f.upper, f.tr.Entry); ok {
				b.mu.Lock()
				f.tr.MaxDD = min(f.tr.MaxDD, dd)
				b.mu.Unlock()
			}
		}
		if ready {
			delete(r.eng.pend, coin) // 今天的日 K 還沒生成 → 留著,下一分鐘再試(換日平倉已做的不會重做)
		}
		for _, tr := range append(append(exits, entries...), dirty...) {
			if s.db != nil {
				s.db.upsertTrade(b.name, tr)
			}
		}
		for _, tr := range exits {
			s.notifyCloseBook(b.name, tr, now, false)
		}
		latest := int64(0)
		if n := len(hours); n > 0 {
			latest = hours[n-1].Ts
		}
		for _, tr := range entries {
			if !r.eng.boot && tr.Status == "open" && tr.OpenTime.UnixMilli() == latest { // 補進來的舊成交不推播
				s.notifyOpenBook(b.name, tr)
			}
		}
		opened += len(entries)
		closedN += len(exits)
		time.Sleep(25 * time.Millisecond)
	}
	if opened+closedN > 0 {
		log.Printf("策略[%s] 進場 %d 筆、出場 %d 筆", b.name, opened, closedN)
	}
}

// VolBrkMarkTick 每 20 秒:用即時價更新持倉的現價 / 最大獲利 / 最大回撤,和待觸發計畫的現價;v2 碰到止盈就平倉。
func (s *Store) VolBrkMarkTick() {
	px := s.livePrices()
	for _, r := range s.vbRunners() {
		s.vbMark(r.b, s.fillOpenPx(px, r.b), time.Now().UTC())
	}
}

func (s *Store) vbMark(b *microBook, px map[string]float64, now time.Time) {
	var closed []*PaperTrade
	b.mu.Lock()
	for _, tr := range b.trades {
		p := px[tr.Coin]
		if p <= 0 || (tr.Status != "open" && tr.Status != "pending") {
			continue
		}
		tr.Cur = roundPx(p)
		if tr.Status == "open" {
			g := pnl(tr.Dir, tr.Entry, p)
			if r2(g) > tr.MaxGain {
				tr.MaxGain, tr.PeakMs = r2(g), now.UnixMilli()
			}
			if g < tr.MaxDD {
				tr.MaxDD = r2(g)
			}
			// 換日後、還沒用收盤價平倉的那一小段不看止盈(那已經是隔天的價格)
			if tr.TP > 0 && p >= tr.TP && tr.OpenTime.UnixMilli()/vbDayMs == now.UnixMilli()/vbDayMs {
				closeTrade(tr, tr.TP, "tp", now)
				closed = append(closed, tr)
			}
		}
	}
	if len(closed) > 0 {
		microTrim(b)
	}
	b.mu.Unlock()
	for _, tr := range closed {
		if s.db != nil {
			s.db.upsertTrade(b.name, tr)
		}
		s.notifyCloseBook(b.name, tr, now, false)
	}
}
