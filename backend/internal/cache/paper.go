package cache

import (
	"fmt"
	"math"
	"sort"
	"strconv"
	"strings"
	"time"
)

// fmtPx formats a price for human display (notifications), picking decimals by
// magnitude and trimming trailing zeros — never scientific notation (%.4g turned
// 62995.2 into "6.3e+04").
func fmtPx(v float64) string {
	dec := 2
	switch {
	case v != 0 && v < 0.01:
		dec = 8
	case v < 1:
		dec = 6
	case v < 100:
		dec = 4
	}
	s := strconv.FormatFloat(v, 'f', dec, 64)
	if strings.Contains(s, ".") {
		s = strings.TrimRight(strings.TrimRight(s, "0"), ".")
	}
	return s
}

// roundPx rounds a computed price (TP/SL) to fmtPx's precision so stored/exported
// values are clean (no 63531.799999999996 float noise).
func roundPx(v float64) float64 {
	dec := 2
	switch {
	case v != 0 && v < 0.01:
		dec = 8
	case v < 1:
		dec = 6
	case v < 100:
		dec = 4
	}
	f := math.Pow10(dec)
	return math.Round(v*f) / f
}

// PaperTrade is one simulated trade taken from a breakout-radar signal. Entry is
// the market price when the signal fired; TP/SL are the radar's fib levels.
type PaperTrade struct {
	ID         string     `json:"id"` // book|coin|dir|opentime; also the manual-close key
	Coin       string     `json:"coin"`
	Dir        string     `json:"dir"`          // long | short
	TF         string     `json:"tf,omitempty"` // 週期標籤(2155多:1h/4h/1d)— 供多週期同頁分類,serve 時填
	Score      int        `json:"score"`
	Entry      float64    `json:"entry"` // fill price (market at signal)
	TP         float64    `json:"tp"`
	SL         float64    `json:"sl"`
	Cur        float64    `json:"cur"`     // latest price
	PnLPct     float64    `json:"pnl_pct"` // live (open) or final (closed)
	Status     string     `json:"status"`  // open | closed
	Outcome    string     `json:"outcome"` // "" | tp | sl | expired | reversed | trail
	OpenTime   time.Time  `json:"open_time"`
	CloseTime  *time.Time `json:"close_time,omitempty"`
	R          float64    `json:"r,omitempty"`        // swing range (for trailing books)
	Peak       float64    `json:"peak,omitempty"`     // best price since entry (trailing books)
	MaxGain    float64    `json:"max_gain,omitempty"` // 最大漲幅%:進場後最高有利波動(峰值價 vs 進場),微策略持續追蹤並持久化
	OI         float64    `json:"oi"`                 // OI % change at entry (radar)
	CVD        float64    `json:"cvd"`                // taker-buy CVD % at entry (radar)
	Funding    float64    `json:"funding"`            // funding rate at entry (persisted)
	CurFunding float64    `json:"cur_funding"`        // live funding rate (transient, set at serve)
	Momentum   string     `json:"momentum,omitempty"` // live momentum light: alive|weak|dead (transient)
	// AI 進場參考信心 (脈衝星v3 only, transient/未持久化, set at serve; 0 = 尚未算/未啟用).
	// 綜合「進場品質 + 5R 目標可達性」,由 marketai 依大盤/4H趨勢/上方壓力/資金費率評分。見 pulsarai.go。
	AIScore   int      `json:"ai_score,omitempty"`
	AITag     string   `json:"ai_tag,omitempty"`
	AIReasons []string `json:"ai_reasons,omitempty"`
	// 保本位 (布林EMA): price reached entry + beAt×(TP−entry) at least once. This is a
	// CUE ONLY — the stop is NOT moved; TP/SL stay exactly as placed at entry. Latched
	// (never un-sets) and persisted, since a 30-day hold will outlive a restart.
	BEHit   bool    `json:"be_hit,omitempty"`
	BEPrice float64 `json:"be_price,omitempty"` // the 保本位 level itself, for display
	// 分批止盈 (multi-TP): TP3 = TP (final). TP1/TP2 are partial targets; Legs = how
	// many TP legs have filled (0..3); Filled = fraction of the position closed so far;
	// Realized = locked-in PnL% from the filled tranches. Zero for single-TP trades.
	TP1      float64 `json:"tp1,omitempty"`
	TP2      float64 `json:"tp2,omitempty"`
	TP3      float64 `json:"tp3,omitempty"` // 第三段分批止盈(僅四段策略如訂單塊 SMC 用;0=三段書不受影響)
	Legs     int     `json:"legs"`
	Filled   float64 `json:"filled,omitempty"`
	Realized float64 `json:"realized,omitempty"`

	// 進場因子快照(脈衝星 v3/v12 進場時記錄,供分組分析,見 entrytags.go)。上面的 OI/CVD/Funding
	// 對這些書 = 12h OI 變化% / 6h CVD% / 最近一次結算費率。0 = 沒記錄。
	OI1h     float64 `json:"oi_1h,omitempty"`
	CVD1h    float64 `json:"cvd_1h,omitempty"`
	LongAcct float64 `json:"long_acct,omitempty"` // 散戶做多帳戶比例 0..1
	Chg24    float64 `json:"chg_24,omitempty"`
	SurgeX   float64 `json:"surge_x,omitempty"`
	BTC1h    float64 `json:"btc_1h,omitempty"`
	Vol24    float64 `json:"vol_24,omitempty"`
	WickPct  float64 `json:"wick_pct,omitempty"` // 進場那根上影線佔全距 %
	EMADist  float64 `json:"ema_dist,omitempty"` // (進場價 − EMA20) / ATR
	BarATR   float64 `json:"bar_atr,omitempty"`  // 進場那根全距 / ATR
	SpikeX   float64 `json:"spike_x,omitempty"`  // 近 6 根最大量 / 截尾基線
	BTC15m   float64 `json:"btc_15m,omitempty"`  // BTC 對上一根 15m 收盤的漲跌%

	// EMA200 / 大盤環境(進場當下,regime.go;0 = 沒資料)
	Ema200Dist float64 `json:"ema200_dist,omitempty"` // 進場價離這個幣 4H EMA200 的 %
	BtcEma200  float64 `json:"btc_ema200,omitempty"`  // BTC 4H 收盤離 BTC 4H EMA200 的 %
	Breadth    float64 `json:"breadth,omitempty"`     // 成交額前 200 幣裡 4H 收在 EMA200 之上的比例 %

	// 進場健康度(脈衝星v12,serve 時由上面的因子算,不存 DB,見 pulsarhealth.go):
	// green 0~1 個紅旗 / yellow 2 個 / red 3 個以上;HealthFlags = 亮起的紅旗(白話)。
	Health      string   `json:"health,omitempty"`
	HealthFlags []string `json:"health_flags,omitempty"`

	// 進場後 1H / 2H / 4H / 8H(流星再加 16H / 24H)的價格相對進場價的漲跌%(脈衝星v12、流星回填,見 afterprice.go)。
	// 跟出場無關,看的是「如果一直抱著」那個時間點的價位。nil = 還沒到時間 / 還沒補。
	After1h  *float64 `json:"after_1h,omitempty"`
	After2h  *float64 `json:"after_2h,omitempty"`
	After4h  *float64 `json:"after_4h,omitempty"`
	After8h  *float64 `json:"after_8h,omitempty"`
	After16h *float64 `json:"after_16h,omitempty"`
	After24h *float64 `json:"after_24h,omitempty"`

	// 唐奇安持倉:目前的 ATR(24)(最新 24 根已收 1h 的平均真實波幅),每小時收盤後更新。
	// 只放記憶體(開機後第一輪就會算回來),不寫 DB。
	ATR float64 `json:"atr,omitempty"`

	// 最大回撤%:進場後到平倉前,價格最不利的位置相對進場價(≤ 0,例如 −3.2)。波動突破、唐奇安會記。
	MaxDD float64 `json:"max_dd,omitempty"`
	// 最大獲利(MaxGain)出現的時間(epoch ms;K 線算的記那根的開盤時間)。唐奇安、波動突破會記。
	PeakMs int64 `json:"peak_ms,omitempty"`
	// SLMovedMs:停損最後一次被往上 / 往下移的時間(分批止盈移保本、追尾…),只在記憶體。
	// 收盤補檢查用它判斷「這根 K 的最低 / 最高點是不是發生在停損移動之前」(slCheckableAt)。
	SLMovedMs int64 `json:"-"`
	// 脈衝星進場因子(entrytags.go):收盤離前 24h 最高價 %(負 = 在高點下方)、BTC 前 4h 漲跌 %
	High24Dist float64 `json:"high24_dist,omitempty"`
	BTC4h      float64 `json:"btc_4h,omitempty"`
	BTC24h     float64 `json:"btc_24h,omitempty"` // BTC 前 24h 漲跌 %(脈衝星v14 的條件 ①)
	RSI14      float64 `json:"rsi14,omitempty"`   // 進場那根的 RSI(14)(簡單平均版,脈衝星v14 的條件 ②)
	// 唐奇安持倉:目前的通道出場價(多單 = 最近 12 根已收 1h 的最低價,空單 = 最高價),
	// 下一根收盤破這個價就在再下一根開盤平倉。每小時收盤後更新,只放記憶體。
	ChanExit float64 `json:"chan_exit,omitempty"`
	// 唐奇安v2 持倉:目前的吊燈停利價(多單 = 進場後最高收盤 − 3 × ATR(24),空單 = 最低收盤 + 3 × ATR),
	// 下一根收盤破這個價就在再下一根開盤平倉。每小時收盤後更新,只放記憶體。
	ChandExit float64 `json:"chand_exit,omitempty"`
	// 唐奇安v4 持倉:目前的鎖利停損價(依最大獲利到過的階梯算,盤中碰到就出)。只放記憶體。
	LockExit float64 `json:"lock_exit,omitempty"`
}

// PaperStats summarises closed trades.
type PaperStats struct {
	Closed   int     `json:"closed"`
	Wins     int     `json:"wins"`
	Losses   int     `json:"losses"`
	WinRate  float64 `json:"win_rate"`
	AvgPnl   float64 `json:"avg_pnl"`
	TotalPnl float64 `json:"total_pnl"`
	Payoff   float64 `json:"payoff"` // 賺賠比 = 平均獲利 ÷ 平均虧損(無虧損=99.99;無獲利=0)
	// 分批止盈 funnel + profit factor (0 when the book isn't multi-TP).
	ProfitFactor float64 `json:"profit_factor"` // 總獲利 ÷ 總虧損
	Tp1          int     `json:"tp1"`           // closed trades that reached TP1 (Legs≥1)
	Tp2          int     `json:"tp2"`           // reached TP2 (Legs≥2)
	Tp3          int     `json:"tp3"`           // reached TP3 / full target (Legs≥3)
	MultiTP      bool    `json:"multi_tp"`      // this book uses 分批止盈 (show the funnel)
}

// PaperState is one tracker tab's payload.
type PaperState struct {
	Open   []*PaperTrade `json:"open"`
	Closed []*PaperTrade `json:"closed"`
	Stats  PaperStats    `json:"stats"`
	Market []MarketBias  `json:"market,omitempty"`  // 大盤指標 (BTC/ETH), display-only
	DCDiag *DCDiag       `json:"dc_diag,omitempty"` // 唐奇安:這一小時的處理紀錄
}

// MarketBias is the current 1h-EMA read of a bellwether coin (BTC/ETH), shown on
// the EMA-strategy page so a user can see whether the broad market is trending up
// or down before reading a small-coin signal. Display-only — it does NOT gate any
// entry. Bias mirrors the EMA-strategy trend definition:
//
//	long   (看漲): EMA5>EMA20 AND close>EMA50
//	short  (看跌): EMA5<EMA20 AND close<EMA50
//	neutral(中性): mixed (e.g. golden but below EMA50)
type MarketBias struct {
	Coin    string  `json:"coin"`
	Bias    string  `json:"bias"`    // long | short | neutral
	Golden  bool    `json:"golden"`  // EMA5 > EMA20
	Above50 bool    `json:"above50"` // close > EMA50
	Price   float64 `json:"price"`
	OK      bool    `json:"ok"` // false = not yet evaluated (before first hourly eval)
}

const (
	paperMaxOpen   = 15
	paperExpiry    = 24 * time.Hour
	paperKeepClose = 500 // in-memory cap(即時 state 用);完整歷史走 DB 分頁 (strathistory.go)
)

// paperBook is one simulated-trading account with its own entry rules. The main
// book is disciplined (high bar, fresh-cross only); the gamble book is loose
// (low bar, chases already-elevated coins) — a live A/B of discipline vs FOMO.
type paperBook struct {
	name         string // "main" | "gamble", persistence key prefix
	minScore     int
	requireCross bool // true: only enter on a fresh cross up; false: chase anything
	cooldown     time.Duration
	trail        float64       // >0: trailing-stop exit (trail×R behind peak); 0: fixed TP/SL
	skipNY       bool          // skip new entries during the NY session (12-18 UTC)
	requireAlign bool          // only enter when OI and CVD both agree with direction
	requireFuel  bool          // only enter when funding is "fuel" (contrarian) for the direction
	requireEMA   bool          // only enter when the multi-TF EMA trend confirms (15m EMA200 + 1h EMA5/20)
	adminOnly    bool          // admin-only book: no user push/TG/real-mirror on open/close; alerts go to admins
	maxSLPct     float64       // >0: skip entries whose SL distance exceeds this % (caps far-SL / liquidation risk)
	posGate      float64       // >0: skip chasing exhaustion — long if range-pos > gate, short if < 1-gate
	expiry       time.Duration // >0: per-book 逾時 (overrides paperExpiry); 0 = 用全域 24h
	plan         *tpPlan       // >nil: 分批止盈 (multi take-profit) instead of a single TP
	trades       []*PaperTrade
	armed        map[string]bool
	lastOpen     map[string]time.Time // coin|dir → last entry time (dedupe guard)
	lastOpenHour map[string]int64     // coin|dir → EMA signal hour we last entered on (emaonly)
}

// isNYSession reports whether t falls in the weak NY block (12-18 UTC), where
// the backtest shows ignition signals perform far worse (US open + macro).
func isNYSession(t time.Time) bool {
	h := t.UTC().Hour()
	return h >= 12 && h < 18
}

// aligned reports whether OI and CVD both confirm the trade direction (the
// "OI+CVD+ for long / OI−CVD− for short" entry, which backtested far stronger
// than the OI/CVD-divergence entry).
func aligned(dir string, oi, cvd float64) bool {
	if dir == "long" {
		return oi > 0 && cvd > 0
	}
	return oi < 0 && cvd < 0
}

func newBook(name string, minScore int, requireCross bool, cooldown time.Duration, trail float64) *paperBook {
	return &paperBook{name: name, minScore: minScore, requireCross: requireCross, cooldown: cooldown, trail: trail, armed: map[string]bool{}, lastOpen: map[string]time.Time{}, lastOpenHour: map[string]int64{}}
}

// PaperTick advances both books from the latest radar + prices. Call on a ticker.
func (s *Store) PaperTick() {
	s.refreshFunding()       // keep the all-coins funding map fresh for entries + tables
	s.refreshEMA(time.Now()) // multi-TF EMA cache (throttled); network before the lock
	radar := s.Radar()
	px := s.livePrices()
	if len(px) == 0 {
		return
	}
	pumpSc := map[string]int{}
	for _, it := range radar.Pump {
		pumpSc[it.Coin] = it.Score
	}
	dumpSc := map[string]int{}
	for _, it := range radar.Dump {
		dumpSc[it.Coin] = it.Score
	}
	now := time.Now()

	s.paperMu.Lock()
	s.tickBook(s.paperMain, radar, px, pumpSc, dumpSc, now)
	s.tickBook(s.paperGamble, radar, px, pumpSc, dumpSc, now)
	s.tickEMAOnly(px, now)
	// persist only DIRTY trades (open, or closed within the last few ticks) —
	// closed rows never change again, and rewriting the full history every tick
	// held paperMu through ~2000 MySQL round-trips, blocking the /api/paper
	// endpoints. Collected under the lock, written after release.
	type dirtyRow struct {
		book string
		tr   *PaperTrade
	}
	var dirty []dirtyRow
	if s.db != nil {
		collect := func(book string, b *paperBook) {
			for _, t := range b.trades {
				if t.Status == "open" || (t.CloseTime != nil && now.Sub(*t.CloseTime) < 3*time.Minute) {
					dirty = append(dirty, dirtyRow{book, t})
				}
			}
		}
		collect("main", s.paperMain)
		collect("gamble", s.paperGamble)
		collect("emaonly", s.paperEMA)
	}
	s.paperMu.Unlock()
	for _, d := range dirty { // only PaperTick's goroutine mutates these fields
		s.db.upsertTrade(d.book, d.tr)
	}
}

func (s *Store) tickBook(b *paperBook, radar RadarData, px map[string]float64, pumpSc, dumpSc map[string]int, now time.Time) {
	// arm sides seen below the bar (only used when requireCross)
	for _, it := range radar.Pump {
		if it.Score < b.minScore {
			b.armed[it.Coin+"|long"] = true
		}
	}
	for _, it := range radar.Dump {
		if it.Score < b.minScore {
			b.armed[it.Coin+"|short"] = true
		}
	}

	recentClose := map[string]time.Time{}
	for _, tr := range b.trades {
		if tr.Status == "closed" && tr.CloseTime != nil {
			k := tr.Coin + "|" + tr.Dir
			if t, ok := recentClose[k]; !ok || tr.CloseTime.After(t) {
				recentClose[k] = *tr.CloseTime
			}
		}
	}

	active := map[string]bool{}
	open := 0
	for _, tr := range b.trades {
		if tr.Status != "open" {
			continue
		}
		active[tr.Coin] = true
		open++
		p := px[tr.Coin]
		if p <= 0 {
			continue
		}
		tr.Cur = p
		tr.PnLPct = pnl(tr.Dir, tr.Entry, p)
		if plan, beOn := s.tpFor(b.name, b.plan); plan != nil {
			// 分批止盈: books partial TPs, ratchets the stop (TP1→保本, TP2→TP1), and
			// closes at TP3 / the (trailed) stop — all on the live price.
			before := tr.Legs
			stepTP(tr, p, plan, beOn, now)
			if tr.Status == "open" && tr.Legs > before { // partial TP1/TP2 filled (TP3 close → close alert covers it)
				s.notifyTPHit(b.name, tr, b.adminOnly, tr.Legs, plan)
			}
		} else if b.trail > 0 {
			// self-heal R/Peak after a restart (not persisted): R from TP/entry,
			// Peak from entry (tr.SL — the live stop — IS persisted, so protection holds)
			if tr.R == 0 {
				tr.R = abs2(tr.TP-tr.Entry) / 0.618
			}
			if tr.Peak == 0 {
				tr.Peak = tr.Entry
			}
			// trailing-stop exit: ratchet the stop behind the peak (tr.SL = live stop)
			if tr.Dir == "long" {
				if p > tr.Peak {
					tr.Peak = p
					if ns := tr.Peak - b.trail*tr.R; ns > tr.SL {
						tr.SL = ns
					}
				}
				if p <= tr.SL {
					closeTrade(tr, tr.SL, "trail", now)
				}
			} else {
				if p < tr.Peak {
					tr.Peak = p
					if ns := tr.Peak + b.trail*tr.R; ns < tr.SL {
						tr.SL = ns
					}
				}
				if p >= tr.SL {
					closeTrade(tr, tr.SL, "trail", now)
				}
			}
		} else {
			// 單段/保本模式:停損可能已被保本機制上調過,所以結果一律交給
			// slOutcome 判定,不能寫死 "sl"(否則獲利出場會被標成 止損 SL)。
			switch tr.Dir {
			case "long":
				if p >= tr.TP {
					closeTrade(tr, tr.TP, "tp", now)
				} else if p <= tr.SL {
					closeTrade(tr, tr.SL, slOutcome(tr), now)
				}
			case "short":
				if p <= tr.TP {
					closeTrade(tr, tr.TP, "tp", now)
				} else if p >= tr.SL {
					closeTrade(tr, tr.SL, slOutcome(tr), now)
				}
			}
		}
		if tr.Status == "open" {
			if (tr.Dir == "long" && dumpSc[tr.Coin] >= b.minScore) ||
				(tr.Dir == "short" && pumpSc[tr.Coin] >= b.minScore) {
				closeTrade(tr, p, "reversed", now)
			}
		}
		exp := paperExpiry
		if b.expiry > 0 { // 每本可覆寫逾時(超新星v2 = 6h)
			exp = b.expiry
		}
		if tr.Status == "open" && now.Sub(tr.OpenTime) > exp {
			closeTrade(tr, p, "expired", now)
		}
		if tr.Status == "closed" { // just closed this tick → alert
			s.notifyTradeClose(b, tr, now)
		}
	}

	consider := func(items []RadarItem, dir string) {
		if !s.StrategyEnabled(b.name) {
			return // strategy switched off by admin: manage open trades but open none
		}
		if b.skipNY && isNYSession(now) {
			return // don't open new positions during the NY session
		}
		for _, it := range items {
			if open >= paperMaxOpen {
				return
			}
			if it.Score < b.minScore || active[it.Coin] {
				continue
			}
			if b.requireAlign && !aligned(dir, it.OIChg, it.CVD) {
				continue // OI and CVD must both confirm the direction
			}
			if b.requireFuel {
				f := s.Funding(it.Coin)
				if !((dir == "long" && f < 0) || (dir == "short" && f > 0)) {
					continue // funding must be contrarian "fuel" for the direction
				}
			}
			if b.requireEMA && !s.emaConfirm(it.Coin, dir) {
				continue // multi-TF EMA trend must confirm the direction
			}
			key := it.Coin + "|" + dir
			if b.requireCross && !b.armed[key] {
				continue // disciplined: need a fresh cross up
			}
			if t, ok := recentClose[key]; ok && now.Sub(t) < b.cooldown {
				continue
			}
			// dedupe: don't re-enter (or re-notify) the same coin+dir within the
			// cooldown window, even if the prior trade's close path missed above
			if t, ok := b.lastOpen[key]; ok && now.Sub(t) < b.cooldown {
				continue
			}
			p := px[it.Coin]
			if p <= 0 || it.TP <= 0 || it.SL <= 0 {
				continue
			}
			if dir == "long" && !(it.TP > p && it.SL < p) {
				continue
			}
			if dir == "short" && !(it.TP < p && it.SL > p) {
				continue
			}
			if cap := s.stratMaxSL(b.name, b.maxSLPct); cap > 0 { // SL 距離超過上限(波動過大的低市值幣)→ 不進場
				if slDist := math.Abs(p-it.SL) / p * 100; slDist > cap {
					continue
				}
			}
			if minTP := s.stratMinTP(b.name); minTP > 0 { // 止盈距離太近(空間不足)→ 不進場
				if tpDist := math.Abs(it.TP-p) / p * 100; tpDist < minTP {
					continue
				}
			}
			if b.posGate > 0 { // 不追竭盡:多單已在 12h 區間高位、空單已在低位 → 立即反轉衝止損的來源
				if (dir == "long" && it.Pos > b.posGate) || (dir == "short" && it.Pos < 1-b.posGate) {
					continue
				}
			}
			if !s.marketAllows(b.name, dir) { // 大盤過濾:大盤明確反向就不開
				continue
			}
			if !s.stockAllowed(b.name, it.Coin) { // 股票代幣過濾:開了就不進股票/商品代幣
				continue
			}
			tr := &PaperTrade{
				ID:   fmt.Sprintf("%s|%s|%s|%d", b.name, it.Coin, dir, now.UnixMilli()),
				Coin: it.Coin, Dir: dir, Score: it.Score, Entry: roundPx(p), TP: roundPx(it.TP), SL: roundPx(it.SL),
				Cur: roundPx(p), Status: "open", OpenTime: now, OI: it.OIChg, CVD: it.CVD,
				Funding: s.Funding(it.Coin),
			}
			if b.trail > 0 { // trailing book: derive R, set peak + initial 0.5R stop
				tr.R = abs2(it.TP-it.SL) / 1.118 // R from radar's 0.618/0.5 levels
				tr.Peak = p
				if dir == "long" {
					tr.SL = p - 0.5*tr.R
				} else {
					tr.SL = p + 0.5*tr.R
				}
			}
			entryPlan, _ := s.tpFor(b.name, b.plan)
			setupTP(tr, entryPlan) // 分批止盈: compute TP1/TP2 at entry (no-op when off)
			b.trades = append(b.trades, tr)
			s.notifyTradeOpen(b, tr)
			active[it.Coin] = true
			b.armed[key] = false
			b.lastOpen[key] = now
			open++
		}
	}
	consider(radar.Pump, "long")
	consider(radar.Dump, "short")

	b.trim()
}

func bookLabel(name string) string {
	switch name {
	case "gamble":
		return "超新星"
	case "gamblev2":
		return "超新星v2"
	case "emaonly":
		return "銀河"
	case "trail":
		return "移動止損"
	case "conv":
		return "冥王星"
	case "bollema":
		return "海王星"
	case "pulsarv3":
		return "脈衝星v3"
	case "pulsarv12":
		return "脈衝星"
	case "pulsarv13":
		return "脈衝星v13"
	case "pulsarv14":
		return "脈衝星v14"
	case "donchian":
		return "唐奇安"
	case "donchianv2":
		return "唐奇安v2"
	case "donchianv3":
		return "唐奇安v3"
	case "donchianv4":
		return "唐奇安v4"
	case "donchianv5":
		return "唐奇安v5"
	case "donchianv6":
		return "唐奇安v6"
	case "donchianv7":
		return "唐奇安v7"
	case "donchianv8":
		return "唐奇安v8"
	case "donchianv9":
		return "唐奇安v9"
	case "donchianv10":
		return "唐奇安v10"
	case "volbrkv2":
		return "波動突破v2"
	case "volbrk":
		return "波動突破"
	case "newsalpha":
		return "消息雷達"
	case "orderblockv2", "orderblockv2_4h":
		return "太陽"
	}
	return "星軌"
}

// notifyTPHit sends a Web Push (軟體, no Telegram) when a 分批止盈 leg fills
// (TP1/TP2/TP3). Public books push to everyone; admin books to admins only. The
// message is built synchronously (reads tr) and sent async so it never blocks the tick.
func (s *Store) notifyTPHit(name string, tr *PaperTrade, adminOnly bool, leg int, plan *tpPlan) {
	if s.pushMgr == nil || !s.notifyOn(name, "tp") { // 後台的「分段止盈通知」開關
		return
	}
	holdBE := plan != nil && plan.holdBE // 銀河:TP1 後停損維持保本,不再上移
	lvl, stop := tr.TP, ""
	switch leg {
	case 1:
		lvl, stop = tr.TP1, " · 止損移保本"
	case 2:
		lvl, stop = tr.TP2, " · 止損移 TP1"
		if holdBE {
			stop = " · 止損維持保本"
		}
	case 3:
		lvl, stop = tr.TP3, " · 止損移 TP2" // 四段策略(訂單塊)的第三段
		if holdBE {
			stop = " · 止損維持保本"
		}
	}
	title := fmt.Sprintf("🎯 %s TP%d 達成", bookLabel(name), leg)
	body := fmt.Sprintf("%s %s @ $%s · 已平 %.0f%%%s", tr.Coin, dirCN(tr.Dir), fmtPx(lvl), tr.Filled*100, stop)
	url := "/?tab=" + bookTab(name)
	// 對象由該策略的 topic(角色 + 使用者自選)決定;adminOnly 已隱含在 topic 的最低角色裡。
	_ = adminOnly
	s.PushSendTopic(stratTopic(name), title, body, url)
}

// notifyBEHit fires the 保本位 cue: price reached entry + beAt×(TP−entry).
// ⚠️ Cue only — the stop is NOT moved (unlike the 分批止盈 ratchet). The trade keeps
// its original TP/SL; this just tells the admin the position has covered its risk.
func (s *Store) notifyBEHit(name string, tr *PaperTrade) {
	if s.pushMgr == nil || s.db == nil || !s.notifyOn(name, "be") { // 後台的「保本位通知」開關
		return
	}
	title := fmt.Sprintf("🛡 %s 已達保本位", bookLabel(name))
	body := fmt.Sprintf("%s %s @ $%s · 止盈止損不變", tr.Coin, dirCN(tr.Dir), fmtPx(tr.BEPrice))
	s.PushSendTopic(stratTopic(name), title, body, "/?tab="+bookTab(name))
}

// bookTab maps a book name to the frontend mainTab, so a push notification can
// deep-link straight to that strategy page (via /?tab=<tab>).
func bookTab(name string) string {
	switch name {
	case "gamble", "emaonly", "conv", "bollema", "pulsarv3", "pulsarv12", "pulsarv13", "pulsarv14", "donchian", "donchianv2", "donchianv3", "donchianv4", "donchianv5", "donchianv6", "donchianv7", "donchianv8", "donchianv9", "donchianv10", "volbrk", "volbrkv2", "orderblockv2", "newsalpha":
		return name
	case "orderblockv2_4h": // 週期共用一個分頁
		return "orderblockv2"
	}
	return "paper" // main
}

func dirCN(dir string) string {
	if dir == "short" {
		return "做空"
	}
	return "做多"
}

func outcomeCN(o string) string {
	switch o {
	case "tp":
		return "止盈 TP"
	case "tp3":
		return "TP3 完整"
	case "tp2sl":
		return "TP2後出場"
	case "tp1sl":
		return "TP1後保本"
	case "besl":
		return "保本出場"
	case "sl":
		return "止損 SL"
	case "trail":
		return "移動止損"
	case "reversed":
		return "反向出場"
	case "expired":
		return "逾時平倉"
	case "hedge":
		return "套保出場"
	case "channel":
		return "通道出場"
	case "chandelier":
		return "吊燈停利"
	case "lock":
		return "鎖利出場"
	case "eod":
		return "換日平倉"
	// 手動平倉對外一律顯示成「逾時平倉」(用戶要求:客戶端不揭露人工介入)。
	// 內部代碼仍是 manual/momdead,DB 紀錄照實留著,後台仍分得出手動與真逾時。
	case "manual", "momdead":
		return "逾時平倉"
	}
	return o
}

func abs2(f float64) float64 {
	if f < 0 {
		return -f
	}
	return f
}

// notifyTradeOpen / notifyTradeClose push paper-trade alerts with a 備註
// (score + levels on open; outcome + P&L + holding time on close). The EMA
// book has no radar fields (score/OI/CVD), so it gets its own signal-style
// format instead of zero-filled radar numbers.
func (s *Store) notifyTradeOpen(b *paperBook, tr *PaperTrade) {
	tradeLogf("OPEN [%s] %s %s 進場=%.6g TP=%.6g SL=%.6g", b.name, tr.Coin, dirCN(tr.Dir), tr.Entry, tr.TP, tr.SL)
	if s.trader != nil { // mirror onto a real Bitunix account — independent of the 開倉通知 toggle
		s.trader.mirrorOpen(b.name, tr)
	}
	if b.adminOnly || !s.notifyOn(b.name, "open") { // 後台的「開倉通知」開關
		return // admin A/B book: silent on open (mirrors 超新星's signals; only its 套保 alerts fire)
	}
	s.PushSendTopic(stratTopic(b.name), bookLabel(b.name)+" 開倉", // Web Push (independent of Telegram)
		fmt.Sprintf("%s %s · 進場 $%s", tr.Coin, dirCN(tr.Dir), fmtPx(tr.Entry)), "/?tab="+bookTab(b.name))
	// Telegram 策略推播已停用(改由 Telegram 推「多空推薦」整點彙整);Web Push 不受影響。
}

// notifyCloseBook is the 平倉 notification keyed by BOOK NAME, so it works for
// every strategy — including 冥王星 and the micro books, which have no paperBook.
// 手動出場走的就是這條(以前只有自動平倉會通知,手動平倉靜悄悄地關掉)。
//
// 推播對象依該策略「目前的分頁權限」決定,而不是寫死的 adminOnly 旗標:
// 管理員專屬的策略只推給管理員;若後台把它開放給 VIP/公開,通知就跟著開放。
// force=true 時忽略「平倉通知」開關 —— 給手動出場用。那是管理員按下按鈕的明確動作,
// 而且若該策略對使用者可見,跟單的人必須知道單子被關了;開關是用來抑制「自動平倉」
// 的噪音,不該連手動操作一起吃掉。
// 回傳是否真的發出通知,方便測試驗證「force 會繞過開關」這條規則。
func (s *Store) notifyCloseBook(book string, tr *PaperTrade, now time.Time, force bool) bool {
	strat := stratKeyOf(book)
	if !force && !s.notifyOn(strat, "close") { // 後台的「平倉通知」開關
		return false
	}
	title := bookLabel(book) + " 平倉"
	if force { // 手動平倉:標題也對外顯示成逾時平倉(force 只用在手動出場路徑)
		title = bookLabel(book) + " 逾時平倉"
	}
	body := fmt.Sprintf("%s %s · 損益 %+.2f%% · 出場 $%s",
		tr.Coin, dirCN(tr.Dir), tr.PnLPct, fmtPx(tr.Cur))
	url := "/?tab=" + bookTab(book)
	// 對象由該策略 topic 決定:角色不足或使用者關閉此策略者不會收到(管理員專屬策略即只推管理員)。
	s.PushSendTopic(stratTopic(book), title, body, url)
	// Telegram 策略推播已停用;Web Push 不受影響。
	return true
}

// notifyOpenBook is the 開倉 counterpart of notifyCloseBook, keyed by BOOK NAME
// so strategies WITHOUT a paperBook — 冥王星(conv)與微策略(火星/海王星/2155多/
// 脈衝星…)— can also fire an open notification. 這些策略原本只發 TP/保本,
// 開倉與平倉完全不通知,後台把開關打開也沒反應。routing 與 notifyCloseBook 一致:
// 管理員專屬的策略只推管理員,開放給 VIP/公開就推所有人;吃「開倉通知」開關。
// 回傳是否通過「開倉通知」開關(方便測試驗證 gating,與 notifyCloseBook 對稱)。
func (s *Store) notifyOpenBook(book string, tr *PaperTrade) bool {
	tradeLogf("OPEN [%s] %s %s 進場=%.6g TP=%.6g SL=%.6g", book, tr.Coin, dirCN(tr.Dir), tr.Entry, tr.TP, tr.SL)
	if s.trader != nil { // mirror onto a real Bitunix account — independent of the 開倉通知 toggle
		s.trader.mirrorOpen(book, tr)
	}
	strat := stratKeyOf(book)
	if !s.notifyOn(strat, "open") { // 後台的「開倉通知」開關
		return false
	}
	title := bookLabel(book) + " 開倉"
	body := fmt.Sprintf("%s %s · 進場 $%s", tr.Coin, dirCN(tr.Dir), fmtPx(tr.Entry)) + healthNote(book, tr)
	url := "/?tab=" + bookTab(book)
	s.PushSendTopic(stratTopic(book), title, body, url)
	// Telegram 策略推播已停用;Web Push 不受影響。
	return true
}

func (s *Store) notifyTradeClose(b *paperBook, tr *PaperTrade, now time.Time) {
	if b.adminOnly || !s.notifyOn(b.name, "close") { // 後台的「平倉通知」開關
		return // admin A/B book: silent on close (visible on its admin page)
	}
	// Web Push (independent of Telegram): fires for EVERY close outcome
	// (tp / sl / trail / reversed / expired).
	s.PushSendTopic(stratTopic(b.name), bookLabel(b.name)+" 平倉",
		fmt.Sprintf("%s %s · 損益 %+.2f%% · 出場 $%s",
			tr.Coin, dirCN(tr.Dir), tr.PnLPct, fmtPx(tr.Cur)), "/?tab="+bookTab(b.name))
	// Telegram 策略推播已停用;Web Push 不受影響。
}

func pnl(dir string, entry, cur float64) float64 {
	if entry == 0 {
		return 0
	}
	if dir == "short" {
		return (entry - cur) / entry * 100
	}
	return (cur - entry) / entry * 100
}

func closeTrade(tr *PaperTrade, exit float64, outcome string, now time.Time) {
	tr.Status = "closed"
	tr.Outcome = stopOutcome(tr, outcome, exit) // 停損價被保本上調過 → 標成 保本出場
	tr.Cur = exit
	// Realized/Filled 仍記錄各批的實際加權結算(內部帳、DB 留存),但「顯示的損益」改採
	// 『已達到的最高 TP 階梯』口徑(settledPnL):已達 TP2 就顯示 TP2、達 TP3 顯示 TP3
	// (不降一階),TP1 後保本被打顯示 TP1,吃到最終 TP 顯示最終那階。單段書 Legs=0 →
	// 就是 pnl(entry,exit)。
	tr.Realized += (1 - tr.Filled) * pnl(tr.Dir, tr.Entry, exit)
	tr.Filled = 1
	tr.PnLPct = round2(settledPnL(tr, exit))
	t := now
	tr.CloseTime = &t
	mirrorClose(tr) // Bitunix 完全跟隨:平掉剩餘(任何平倉原因都跟)
}

func (b *paperBook) trim() {
	var open, closed []*PaperTrade
	for _, tr := range b.trades {
		if tr.Status == "open" {
			open = append(open, tr)
		} else {
			closed = append(closed, tr)
		}
	}
	sort.Slice(closed, func(i, j int) bool { return closed[i].CloseTime.After(*closed[j].CloseTime) })
	if len(closed) > paperKeepClose {
		closed = closed[:paperKeepClose]
	}
	b.trades = append(open, closed...)
}

func (b *paperBook) state() PaperState {
	st := PaperState{Open: []*PaperTrade{}, Closed: []*PaperTrade{}}
	st.Stats.MultiTP = b.plan != nil
	var sumPnl, grossWin, grossLoss float64
	for _, tr := range b.trades {
		if tr.Status == "open" {
			st.Open = append(st.Open, tr)
			continue
		}
		st.Closed = append(st.Closed, tr)
		st.Stats.Closed++
		sumPnl += tr.PnLPct
		if tr.PnLPct > 0 {
			st.Stats.Wins++
		} else {
			st.Stats.Losses++
		}
		tpStats(tr, &st.Stats.Tp1, &st.Stats.Tp2, &st.Stats.Tp3, &grossWin, &grossLoss)
	}
	sort.Slice(st.Open, func(i, j int) bool { return st.Open[i].OpenTime.After(st.Open[j].OpenTime) })
	sort.Slice(st.Closed, func(i, j int) bool { return st.Closed[i].CloseTime.After(*st.Closed[j].CloseTime) })
	if st.Stats.Closed > 0 {
		st.Stats.WinRate = round2(float64(st.Stats.Wins) / float64(st.Stats.Closed) * 100)
		st.Stats.AvgPnl = round2(sumPnl / float64(st.Stats.Closed))
		st.Stats.TotalPnl = round2(sumPnl)
		if grossLoss > 0 {
			st.Stats.ProfitFactor = round2(grossWin / grossLoss)
		} else if grossWin > 0 {
			st.Stats.ProfitFactor = 99.99
		}
		st.Stats.Payoff = payoffOf(grossWin, grossLoss, st.Stats.Wins, st.Stats.Losses)
	}
	return st
}

// payoffOf 賺賠比 = 平均獲利 ÷ 平均虧損。無虧損(全贏)回 99.99;無獲利回 0。
func payoffOf(grossWin, grossLoss float64, wins, losses int) float64 {
	if wins == 0 {
		return 0
	}
	if losses == 0 || grossLoss <= 0 {
		return 99.99
	}
	avgWin := grossWin / float64(wins)
	avgLoss := grossLoss / float64(losses)
	if avgLoss <= 0 {
		return 99.99
	}
	return round2(avgWin / avgLoss)
}

// Paper = disciplined; Gamble = loose; Premium = aligned + funding-fuel control.
func (s *Store) Paper() PaperState  { return s.serve(s.paperMain, 55) }
func (s *Store) Gamble() PaperState { return s.serve(s.paperGamble, 50) }

// TeaseRow 是免費牆 teaser 的一列:只露「幣種 / 方向 / 入場價」,不含止盈止損/損益等。
type TeaseRow struct {
	Coin  string  `json:"coin"`
	Dir   string  `json:"dir"` // long | short
	Entry float64 `json:"entry"`
}

// StratTeaserData 是 /api/strat-teaser 的回應:某 VIP 策略「進行中」持倉的精簡預覽,
// 給尚未升級的會員看到有哪些單(幣種/入場價/方向),完整明細仍需 VIP。
type StratTeaserData struct {
	Locked bool       `json:"locked"`
	Book   string     `json:"book"`
	Open   []TeaseRow `json:"open"`  // 進行中持倉(僅三欄)
	Count  int        `json:"count"` // 進行中總數
}

// StratTeaser 回某策略書進行中持倉的精簡預覽(只露幣種/方向/入場價)。
func (s *Store) StratTeaser(book string) StratTeaserData {
	var open []*PaperTrade
	switch book {
	case "paper":
		open = s.Paper().Open
	case "gamble":
		open = s.Gamble().Open
	case "emaonly":
		open = s.EMAOnly().Open
	case "conv":
		open = s.ConvState().Open
	}
	out := StratTeaserData{Locked: true, Book: book, Open: []TeaseRow{}}
	for _, t := range open {
		if t == nil {
			continue
		}
		out.Open = append(out.Open, TeaseRow{Coin: t.Coin, Dir: t.Dir, Entry: t.Entry})
	}
	out.Count = len(out.Open)
	return out
}

// ExportTrades returns a book's full trade history for CSV export, oldest-first.
// Prefers SQLite (complete history) and falls back to the in-memory book (whose
// closed list is capped) if persistence is off or empty. book is one of
// main|gamble|emaonly.
func (s *Store) ExportTrades(book string) []*PaperTrade {
	if s.db != nil {
		var all []*PaperTrade
		for _, name := range stratBooks(book) { // 多本策略(雙子星兩腿)一起匯出
			all = append(all, s.db.loadTrades(name)...)
		}
		if len(all) > 0 {
			return all
		}
	}
	if IsPulsarBook(book) { // 脈衝星家族:沒 DB 時退回記憶體
		var out []*PaperTrade
		for _, mb := range s.pulsarBooksByName(book) {
			mb.mu.Lock()
			out = append(out, mb.trades...)
			mb.mu.Unlock()
		}
		return out
	}
	if mb := map[string]*microBook{"donchian": s.donchianBook, "donchianv2": s.donchianV2Book, "donchianv3": s.donchianV3Book, "donchianv4": s.donchianV4Book, "donchianv5": s.donchianV5Book, "donchianv6": s.donchianV6Book, "donchianv7": s.donchianV7Book, "donchianv8": s.donchianV8Book, "donchianv9": s.donchianV9Book, "donchianv10": s.donchianV10Book, "volbrk": s.volBrkBook, "volbrkv2": s.volBrkV2Book}[book]; mb != nil {
		mb.mu.Lock() // 唐奇安 / 波動突破:沒 DB 時退回記憶體(待觸發計畫不算交易,不匯出)
		defer mb.mu.Unlock()
		var out []*PaperTrade
		for _, tr := range mb.trades {
			if tr.Status != "pending" {
				out = append(out, tr)
			}
		}
		return out
	}
	s.paperMu.Lock()
	defer s.paperMu.Unlock()
	var b *paperBook
	switch book {
	case "gamble":
		b = s.paperGamble
	case "emaonly":
		b = s.paperEMA
	default:
		b = s.paperMain
	}
	if b == nil {
		return nil
	}
	out := make([]*PaperTrade, len(b.trades))
	copy(out, b.trades)
	return out
}

// IsPulsarBook 回報 book 是否為脈衝星家族(可匯出 CSV)。
func IsPulsarBook(book string) bool {
	switch book {
	case "pulsarv3", "pulsarv12", "pulsarv13", "pulsarv14":
		return true
	}
	return false
}

// pulsarBooksByName 依名稱取脈衝星家族的 book(非家族回 nil)。
func (s *Store) pulsarBooksByName(book string) []*microBook {
	if b := s.pulsarBookByName(book); b != nil {
		return []*microBook{b}
	}
	return nil
}

// pulsarBookByName 依名稱取脈衝星家族的單一 book(非家族或未初始化回 nil)。
func (s *Store) pulsarBookByName(book string) *microBook {
	switch book {
	case "pulsarv3":
		return s.pulsarV3Book
	case "pulsarv12":
		return s.pulsarV12Book
	case "pulsarv13":
		return s.pulsarV13Book
	case "pulsarv14":
		return s.pulsarV14Book
	}
	return nil
}

// EMAOnly = standalone EMA cross book (signals only; no scan watchlist).
func (s *Store) EMAOnly() PaperState { return s.serveEMA(s.paperEMA) }

// serveEMA snapshots the standalone EMA book, stamping only live funding, and
// attaches the 大盤 (BTC/ETH) EMA bias for display.
func (s *Store) serveEMA(b *paperBook) PaperState {
	px := s.livePrices() // read before the lock (own locking)
	market := []MarketBias{s.marketBias("BTC", px), s.marketBias("ETH", px)}
	s.paperMu.Lock()
	defer s.paperMu.Unlock()
	st := b.state()
	for _, tr := range st.Open {
		tr.CurFunding = s.Funding(tr.Coin)
	}
	st.Market = market
	return st
}

// marketBias reads a bellwether coin's cached 1h-EMA state into a display-only
// bias (看漲/看跌/中性). ok=false until the first hourly eval has run.
func (s *Store) marketBias(coin string, px map[string]float64) MarketBias {
	mb := MarketBias{Coin: coin, Bias: "neutral", Price: px[coin]}
	st, ok := s.emaLookup(coin)
	if !ok {
		return mb
	}
	mb.OK = true
	mb.Golden = st.golden
	mb.Above50 = st.above50
	switch {
	case st.longReady:
		mb.Bias = "long"
	case st.shortReady:
		mb.Bias = "short"
	}
	return mb
}

// marketDir 回傳「大盤方向」:唯有 BTC 與 ETH 的 1h EMA 讀數「同向」時才明確(long/short);
// 任何分歧或含中性 → "neutral"(視為不明)。與銀河的方向定義同源(EMA5/20/50 on 1h)。
func (s *Store) marketDir() string {
	b, okb := s.emaLookup("BTC")
	e, oke := s.emaLookup("ETH")
	if !okb || !oke {
		return "neutral"
	}
	if b.longReady && e.longReady {
		return "long"
	}
	if b.shortReady && e.shortReady {
		return "short"
	}
	return "neutral"
}

// marketAllows 回報某策略要開 dir 方向的單時是否通過「大盤過濾」:過濾關 → 一律放行;
// 大盤不明(中性/分歧)→ 放行(照策略自己);大盤明確 → 只放行與大盤同向的單。
func (s *Store) marketAllows(name, dir string) bool {
	if !s.StratConfigOf(name).MktFilter {
		return true
	}
	if d := s.marketDir(); d != "neutral" {
		return dir == d
	}
	return true
}

// stockAllowed 回報某策略是否可進 coin 的單:未開「股票代幣過濾」→ 一律可;開了 → 只放行
// 加密幣(擋掉代幣化股票/商品,未知則放行不誤殺)。
func (s *Store) stockAllowed(name, coin string) bool {
	if !s.StratConfigOf(name).StockFilter {
		return true
	}
	return s.cryptoOnly(coin, nil)
}

// serve snapshots a book and stamps live funding + momentum onto open trades.
// The radar is read before taking paperMu to avoid holding it during a recompute.
func (s *Store) serve(b *paperBook, gate int) PaperState {
	radar := s.Radar()
	pumpItem := map[string]RadarItem{}
	dumpItem := map[string]RadarItem{}
	for _, it := range radar.Pump {
		pumpItem[it.Coin] = it
	}
	for _, it := range radar.Dump {
		dumpItem[it.Coin] = it
	}
	s.paperMu.Lock()
	defer s.paperMu.Unlock()
	st := b.state()
	for _, tr := range st.Open {
		tr.CurFunding = s.Funding(tr.Coin)
		tr.Momentum = momentumLight(tr, pumpItem, dumpItem, gate)
	}
	return st
}

// momentumLight grades whether the entry's momentum is still alive, using the
// live radar: ignition score still ≥ gate, and CVD still confirming direction.
// alive = both hold; weak = one holds; dead = neither / dropped off the radar.
func momentumLight(tr *PaperTrade, pump, dump map[string]RadarItem, gate int) string {
	var it RadarItem
	var found bool
	if tr.Dir == "long" {
		it, found = pump[tr.Coin]
	} else {
		it, found = dump[tr.Coin]
	}
	if !found {
		return "dead" // no longer igniting in our direction
	}
	good := 0
	if it.Score >= gate {
		good++
	}
	if (tr.Dir == "long" && it.CVD > 0) || (tr.Dir == "short" && it.CVD < 0) {
		good++
	}
	switch good {
	case 2:
		return "alive"
	case 1:
		return "weak"
	default:
		return "dead"
	}
}
