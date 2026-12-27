package cache

import (
	"encoding/json"
	"log"
	"math"
	"strings"
	"time"
)

// strategy_ctl.go: admin controls shared by all strategies —
//   1. per-strategy on/off switch (disabled = won't OPEN new trades; open ones keep
//      running until they hit TP/SL). Persisted in site_config ("strat_disabled").
//   2. per-strategy tuning (類型 tags / 風控警語 / 最大止損% / 保本 / 分批止盈),
//      persisted as one JSON blob ("strat_cfg"); defaults mirror the code config.
//   3. manual exit of an open trade at market, recorded as 動能衰弱 (momdead).

// allStrategies is the canonical strategy set for the admin 開關 UI.
var allStrategies = []string{"main", "gamble", "emaonly", "conv", "bollema", "pulsarv3", "pulsarv12", "pulsarv13", "pulsarv14", "donchian", "donchianv2", "donchianv3", "donchianv4", "donchianv5", "donchianv6", "donchianv7", "donchianv8", "donchianv9", "donchianv10", "volbrk", "volbrkv2", "orderblockv2", "newsalpha"}

// StratCfg is the admin-editable per-strategy tuning, persisted as one JSON blob
// in site_config ("strat_cfg"). Every field is seeded from stratDefaults — which
// mirror the hard-coded book config — so an untouched strategy behaves exactly as
// before. The on/off switch stays in its own key (strat_disabled) and is separate.
type StratCfg struct {
	Tags     []string `json:"tags"`       // 類型(可多選):激進/保守/高頻/低頻/長線/短線
	ShowRisk bool     `json:"show_risk"`  // 策略頁顯示「風險較大,請謹慎操作」警語
	MaxSLPct float64  `json:"max_sl_pct"` // >0: 止損距離超過此 % 就不開新單(0 = 不限制)
	MinTPPct float64  `json:"min_tp_pct"` // >0: 止盈距離小於此 % 就不開新單(0 = 不限制)

	// 大盤過濾:開時只在「大盤方向」與進場方向一致才開(BTC+ETH 1h EMA 同向才算明確;
	// 中性/分歧則不介入,照策略自己)。預設關。
	MktFilter bool `json:"mkt_filter"`

	// 股票代幣過濾:開時不進「代幣化股票/商品」(NVDA/TSLA/XAG…)的單,只做加密幣。預設關。
	StockFilter bool `json:"stock_filter"`

	// 出場模式,三選一。分批止盈與保本互斥:保本是靠 TP1 觸發的,
	// 兩者混用只會得到「開了保本卻永遠不觸發」的假設定。
	//   split      = 分批止盈(TP1/TP2/TP3 三段,TP1 後移保本、TP2 後鎖 TP1)
	//   breakeven  = 單段止盈 + 走到 BeAtPct 時把止損移到保本
	//   single     = 單段止盈,止損不動
	ExitMode string `json:"exit_mode"`

	// ── split 模式參數(百分比,0–100)──
	SplitA  float64 `json:"split_a"`  // TP1 位置:進場→最終止盈的百分之幾
	SplitB  float64 `json:"split_b"`  // TP2 位置
	SplitW1 float64 `json:"split_w1"` // TP1 平掉的倉位%
	SplitW2 float64 `json:"split_w2"` // TP2 平掉的倉位%
	SplitW3 float64 `json:"split_w3"` // TP3 平掉的倉位%

	// ── 保本參數(百分比)──
	BeAtPct  float64 `json:"be_at_pct"`  // breakeven 模式:走到止盈的百分之幾時移止損
	BeBufPct float64 `json:"be_buf_pct"` // 保本價緩衝:進場價 ±此%(避免剛好掃在進場價)

	// ── 保本位提示(純通知,永不改動止盈止損)──
	// 與上面的 breakeven 是兩回事:這個只發「🛡 已達保本位」通知,倉位照原本 TP/SL 跑。
	BeCuePct float64 `json:"be_cue_pct"` // >0 啟用,走到止盈的百分之幾時提示

	// ── 通知開關 ──
	NotifyOpen  bool `json:"notify_open"`  // 開倉
	NotifyClose bool `json:"notify_close"` // 平倉
	NotifyTP    bool `json:"notify_tp"`    // 分段止盈達成(TP1/TP2/TP3)
	NotifyBE    bool `json:"notify_be"`    // 已達保本位提示
}

// stratTags is the allowed 類型 vocabulary (three mutually-exclusive axes, but a
// strategy normally carries one from each, e.g. 超新星 = 激進+高頻+短線).
var stratTags = []string{"激進", "保守", "高頻", "低頻", "長線", "短線"}

// stratDefaults mirrors the code config of each book, so the admin panel opens
// showing what the strategy actually does today. Keep in sync with NewStore.
// 每一項都必須重現該策略「現在」的行為 —— split 的位置/比例直接抄自
// multitp.go 的三組預設,改 NewStore 或 tpPlan 時要同步這裡。
var stratDefaults = map[string]StratCfg{
	// 順勢組:tpMomentum(位置 40/70、分批 40/30/30)
	"main":   {Tags: []string{"保守", "低頻"}, ExitMode: "split", SplitA: 40, SplitB: 70, SplitW1: 40, SplitW2: 30, SplitW3: 30, BeBufPct: 0.05, NotifyOpen: true, NotifyClose: true, NotifyTP: true},
	"gamble": {Tags: []string{"激進", "高頻", "短線"}, MaxSLPct: 12, ExitMode: "split", SplitA: 40, SplitB: 70, SplitW1: 40, SplitW2: 30, SplitW3: 30, BeBufPct: 0.05, NotifyOpen: true, NotifyClose: true, NotifyTP: true},
	// 銀河:分批 40/30/30;引擎層用 tpEMAHoldBE(TP2 後止損留在保本,store.go)。
	"emaonly": {Tags: []string{"高頻", "短線"}, ExitMode: "split", SplitA: 40, SplitB: 70, SplitW1: 40, SplitW2: 30, SplitW3: 30, BeBufPct: 0.05, NotifyOpen: true, NotifyClose: true, NotifyTP: true},
	"conv":    {Tags: []string{"保守", "低頻", "長線"}, ExitMode: "split", SplitA: 40, SplitB: 70, SplitW1: 40, SplitW2: 30, SplitW3: 30, BeBufPct: 0.05, NotifyOpen: true, NotifyClose: true, NotifyTP: true},
	// 布林EMA:單段 1:3 RR,並有「走到 30% 發保本位提示」的純通知機制(不動止損)
	"bollema": {Tags: []string{"保守", "低頻", "長線"}, ExitMode: "single", BeCuePct: 30, NotifyBE: true},
	// 脈衝星v3:ATR 自適應 + 追尾 runner。ExitMode 須為 split 才會觸發 tpFor;結構(TP1=1R/
	// TP2=2R/追尾)來自 tpPulsarV3,SplitA/B 對 rMult 無效;比例 50/25/25 由此驅動。
	"pulsarv3": {Tags: []string{"爆量", "埋伏", "多單", "ATR", "runner"}, ExitMode: "split", SplitA: 50, SplitB: 75, SplitW1: 50, SplitW2: 25, SplitW3: 25, BeBufPct: 0.05},
	// 脈衝星v12:盤中書(不等收K),出場同 v3 家族。
	"pulsarv12": {Tags: []string{"爆量", "盤中", "多單"}, ExitMode: "split", SplitA: 50, SplitB: 75, SplitW1: 50, SplitW2: 25, SplitW3: 25, BeBufPct: 0.05},
	// 脈衝星v13:跌深後的強勢爆量反彈,0.75R 一次全出(單段,止盈價由訊號給)。
	"pulsarv13": {Tags: []string{"爆量", "反彈", "多單"}, ExitMode: "single"},
	// 脈衝星v14:BTC 24h 跌 ≥0.8% + RSI ≤66,1.5R 一次全出、8h 逾時(單段)。
	"pulsarv14": {Tags: []string{"爆量", "反彈", "多單"}, ExitMode: "single"},
	// 唐奇安 / 波動突破:出場邏輯各自在 donchian.go / volbrk.go(通道 / 停損、換日平倉),不吃分批設定。
	"donchian": {Tags: []string{"趨勢", "通道突破", "多空", "1h"}, ExitMode: "single"},
	// 唐奇安v2:v1 + 吊燈停利 3×ATR(donchian.go)。
	"donchianv2": {Tags: []string{"趨勢", "通道突破", "吊燈停利", "多空", "1h"}, ExitMode: "single"},
	// 唐奇安v3:成交額前 30,336 根突破 + 通道寬度 + 48h 停損冷卻;24 根通道 + 吊燈 4×ATR(donchian.go)。
	"donchianv3": {Tags: []string{"趨勢", "通道突破", "吊燈停利", "多空", "1h", "前30"}, ExitMode: "single"},
	// 唐奇安v4:v2 + 進場濾網(突破 K ≤ 2.2×ATR、前 24h ≤ 11%)+ 漸進鎖利(donchian.go)。
	"donchianv4": {Tags: []string{"趨勢", "通道突破", "鎖利", "多空", "1h"}, ExitMode: "single"},
	// 唐奇安v5:v2 + 進場二選一(突破 K ≤ 2.5×ATR 或前 72h ≥ 15%)+ 漸進鎖利(donchian.go)。
	"donchianv5": {Tags: []string{"趨勢", "通道突破", "大單", "鎖利", "多空", "1h"}, ExitMode: "single"},
	// 唐奇安v6:v2 進場 + 停損上限 10% + v6 鎖利(到 +10% 鎖 +5.5% 起)(donchian.go)。
	"donchianv6": {Tags: []string{"趨勢", "通道突破", "保住獲利", "鎖利", "多空", "1h"}, ExitMode: "single"},
	// 唐奇安v7:v6 + 進場前 24h 散戶多空比往同方向擠就不進(donchian.go)。
	"donchianv7": {Tags: []string{"趨勢", "通道突破", "保住獲利", "鎖利", "散戶情緒", "多空", "1h"}, ExitMode: "single"},
	// 唐奇安v8:v6 + 提早保護(donchian.go)。唐奇安v9:v8 + 盤整夠窄才進。
	"donchianv8": {Tags: []string{"趨勢", "通道突破", "保住獲利", "鎖利", "多空", "1h"}, ExitMode: "single"},
	"donchianv9": {Tags: []string{"趨勢", "通道突破", "盤整突破", "保住獲利", "鎖利", "多空", "1h"}, ExitMode: "single"},
	// 唐奇安v10:v8 + 24h 上漲的幣超過 60% 就不做多。
	"donchianv10": {Tags: []string{"趨勢", "通道突破", "大盤過濾", "保住獲利", "鎖利", "多空", "1h"}, ExitMode: "single"},
	"volbrk":      {Tags: []string{"日內", "波動突破", "多單", "換日平倉"}, ExitMode: "single"},
	"volbrkv2":    {Tags: []string{"日內", "波動突破", "多單", "換日平倉", "固定止盈"}, ExitMode: "single"},
	// 消息雷達模擬單:單段止盈 / 止損(依消息分類固定 %),最多持有 1 小時。
	"newsalpha": {Tags: []string{"消息面", "資訊落差", "多空"}, ExitMode: "single"},
	// SplitA/B 對太陽無效(TP 位由 smcFibTPLevels 依斐波格覆蓋);TP1→保本、TP2→止損移到 TP1。
	// 太陽(原訂單塊v2):三段斐波止盈 0.618/1.13/1.618,分批 40/30/30,止損 fib−0.13;進場區 0-0.236;1h/4h。
	"orderblockv2": {Tags: []string{"SMC", "訂單塊", "斐波", "多空", "深回撤"}, ExitMode: "split", SplitA: 50, SplitB: 75, SplitW1: 40, SplitW2: 30, SplitW3: 30, BeBufPct: 0.05, NotifyOpen: true, NotifyClose: true, NotifyTP: true},
}

// StrategyState is one strategy's row for the admin UI: on/off + editable config.
type StrategyState struct {
	Name    string `json:"name"`
	Label   string `json:"label"`
	Enabled bool   `json:"enabled"`
	StratCfg
}

// loadStratOff restores the disabled-strategy set from site_config at startup.
func (s *Store) loadStratOff() {
	if s.db == nil {
		return
	}
	off := map[string]bool{}
	for _, n := range strings.Split(s.db.getConfig("strat_disabled"), ",") {
		if n = strings.TrimSpace(n); n != "" {
			off[n] = true
		}
	}
	s.stratMu.Lock()
	s.stratOff = off
	s.stratMu.Unlock()
}

// IsStrategy 回報 key 是否為已知策略(給 DB 分頁 API 白名單用)。
func IsStrategy(key string) bool {
	for _, n := range allStrategies {
		if n == key {
			return true
		}
	}
	return false
}

// StrategyEnabled reports whether a strategy may open new trades.
func (s *Store) StrategyEnabled(name string) bool {
	s.stratMu.RLock()
	defer s.stratMu.RUnlock()
	return !s.stratOff[name]
}

// SetStrategyEnabled toggles a strategy's entry switch (admin) and persists it.
func (s *Store) SetStrategyEnabled(name string, on bool) {
	s.stratMu.Lock()
	if on {
		delete(s.stratOff, name)
	} else {
		s.stratOff[name] = true
	}
	var off []string
	for n := range s.stratOff {
		off = append(off, n)
	}
	s.stratMu.Unlock()
	if s.db != nil {
		s.db.setConfig("strat_disabled", strings.Join(off, ","))
	}
}

// loadStratCfg restores the admin per-strategy config blob at startup.
func (s *Store) loadStratCfg() {
	cfg := map[string]StratCfg{}
	if s.db != nil {
		if raw := s.db.getConfig("strat_cfg"); raw != "" {
			if err := json.Unmarshal([]byte(raw), &cfg); err != nil {
				log.Printf("strat_cfg: bad json, falling back to defaults: %v", err)
				cfg = map[string]StratCfg{}
			}
		}
	}
	s.stratMu.Lock()
	s.stratCfg = cfg
	s.stratMu.Unlock()
}

// StratConfigOf returns a strategy's effective config: the code default, with any
// admin override applied. Unknown names get the zero config (no filter, no split).
func (s *Store) StratConfigOf(name string) StratCfg {
	s.stratMu.RLock()
	defer s.stratMu.RUnlock()
	return s.stratCfgLocked(name)
}

// stratCfgLocked resolves default+override. Caller holds stratMu (R or W).
func (s *Store) stratCfgLocked(name string) StratCfg {
	if c, ok := s.stratCfg[name]; ok {
		return c
	}
	return stratDefaults[name]
}

// SetStrategyConfig stores an admin edit and persists the whole blob. Tags are
// filtered to the known vocabulary and MaxSLPct is clamped to a sane range.
func (s *Store) SetStrategyConfig(name string, c StratCfg) bool {
	if _, ok := stratDefaults[name]; !ok {
		return false
	}
	var tags []string
	for _, t := range c.Tags {
		for _, ok := range stratTags {
			if t == ok {
				tags = append(tags, t)
				break
			}
		}
	}
	c.Tags = tags
	clamp := func(v float64, lo, hi float64) float64 {
		if v < lo {
			return lo
		}
		if v > hi {
			return hi
		}
		return v
	}
	// 切到「保本/單段」時,表單不會送分段參數 —— 若直接夾到下限,使用者切回分批
	// 就會拿到壞掉的 1/1。沒送到的分段參數一律沿用原本的值。
	prev := s.StratConfigOf(name)
	if c.SplitA == 0 {
		c.SplitA = prev.SplitA
	}
	if c.SplitB == 0 {
		c.SplitB = prev.SplitB
	}
	if c.SplitW1 == 0 && c.SplitW2 == 0 && c.SplitW3 == 0 {
		c.SplitW1, c.SplitW2, c.SplitW3 = prev.SplitW1, prev.SplitW2, prev.SplitW3
	}
	c.MaxSLPct = clamp(c.MaxSLPct, 0, 100)
	c.SplitA = clamp(c.SplitA, 1, 99)
	c.SplitB = clamp(c.SplitB, 1, 99)
	c.SplitW1, c.SplitW2, c.SplitW3 = clamp(c.SplitW1, 0, 100), clamp(c.SplitW2, 0, 100), clamp(c.SplitW3, 0, 100)
	c.BeAtPct = clamp(c.BeAtPct, 0, 99)
	c.BeBufPct = clamp(c.BeBufPct, 0, 5)
	c.BeCuePct = clamp(c.BeCuePct, 0, 99)
	if c.ExitMode != "split" && c.ExitMode != "breakeven" && c.ExitMode != "single" {
		c.ExitMode = "single"
	}
	if c.ExitMode == "split" && c.SplitB <= c.SplitA {
		c.SplitB = math.Min(99, c.SplitA+10) // TP2 必須在 TP1 之後,否則分段會退化
	}
	s.stratMu.Lock()
	s.stratCfg[name] = c
	blob, err := json.Marshal(s.stratCfg)
	s.stratMu.Unlock()
	if err == nil && s.db != nil {
		s.db.setConfig("strat_cfg", string(blob))
	}
	return true
}

// ResetStrategyConfig drops a strategy's override so it falls back to the code
// default. Without this a bad edit (or a config written by an older build) can
// only be undone by hand-editing the DB.
func (s *Store) ResetStrategyConfig(name string) bool {
	if _, ok := stratDefaults[name]; !ok {
		return false
	}
	s.stratMu.Lock()
	delete(s.stratCfg, name)
	blob, err := json.Marshal(s.stratCfg)
	s.stratMu.Unlock()
	if err == nil && s.db != nil {
		s.db.setConfig("strat_cfg", string(blob))
	}
	return true
}

// stratMaxSL is the entry-time SL-distance cap for a strategy: the admin override
// when set, else the book's own hard-coded value.
// slWithinCap 回傳「這筆的止損距離是否在後台設定的最大止損% 之內」。
// cap<=0(不限制)或 entry<=0(算不出百分比)都視為通過。
// 進場路徑統一用這支,避免像銀河/冥王星那樣漏掉濾網、後台設了卻沒作用。
func (s *Store) slWithinCap(strat string, entry, sl float64) bool {
	cap := s.stratMaxSL(strat, 0)
	if cap <= 0 || entry <= 0 {
		return true
	}
	return math.Abs(entry-sl)/entry*100 <= cap
}

// tpAboveMin reports whether the TP distance meets the strategy's 最小止盈%
// (0 = no limit). Entry path helper so every book enforces it consistently.
func (s *Store) tpAboveMin(strat string, entry, tp float64) bool {
	min := s.stratMinTP(strat)
	if min <= 0 || entry <= 0 {
		return true
	}
	return math.Abs(tp-entry)/entry*100 >= min
}

func (s *Store) stratMaxSL(name string, bookDefault float64) float64 {
	s.stratMu.RLock()
	defer s.stratMu.RUnlock()
	if _, ok := s.stratCfg[name]; ok {
		return s.stratCfgLocked(name).MaxSLPct
	}
	return bookDefault
}

// stratMinTP returns the min take-profit distance %: entries whose TP is closer
// than this to entry are skipped. 0 = no limit. Admin override, else 0 (no default).
func (s *Store) stratMinTP(name string) float64 {
	s.stratMu.RLock()
	defer s.stratMu.RUnlock()
	if _, ok := s.stratCfg[name]; ok {
		return s.stratCfgLocked(name).MinTPPct
	}
	return 0
}

// tpFor resolves a strategy's runtime 分批止盈 setup from its admin config.
// Returns the plan to use (nil = 單段止盈) and whether the TP1→保本 stop move is on.
// The plan is built from the configured percentages, so an admin edit takes effect
// on the next entry without touching code. `base` only supplies minSplitPct.
func (s *Store) tpFor(name string, base *tpPlan) (*tpPlan, bool) {
	c := s.StratConfigOf(name)
	if c.ExitMode != "split" {
		return nil, false // 保本/單段模式沒有分段,TP1→保本 自然也不適用
	}
	minSplit := 0.008
	if base != nil && base.minSplitPct > 0 {
		minSplit = base.minSplitPct
	}
	w1, w2, w3 := c.SplitW1/100, c.SplitW2/100, c.SplitW3/100
	if sum := w1 + w2 + w3; sum > 0 && (sum < 0.999 || sum > 1.001) {
		w1, w2, w3 = w1/sum, w2/sum, w3/sum // 比例沒加到 100% 就正規化,免得倉位算錯
	}
	if base != nil && base.rMult {
		// R 倍數 / 追尾結構(脈衝星v3)來自 book 的 base plan;比例與保本緩衝仍可由後台調。
		p := *base
		p.w1, p.w2, p.w3 = w1, w2, w3
		p.beBuf = c.BeBufPct / 100
		return &p, true
	}
	return &tpPlan{
		a: c.SplitA / 100, b: c.SplitB / 100,
		w1: w1, w2: w2, w3: w3,
		beBuf: c.BeBufPct / 100, minSplitPct: minSplit,
		holdBE: base != nil && base.holdBE, // 保留 base 的 holdBE(銀河:TP1 後停損維持保本)
	}, true
}

// beFor returns the 保本 (stop-moving) trigger fraction for a strategy, or 0 when
// that mode is off. Distinct from beCueFor — this one MOVES the stop.
func (s *Store) beFor(name string) (float64, float64) {
	c := s.StratConfigOf(name)
	if c.ExitMode != "breakeven" || c.BeAtPct <= 0 {
		return 0, 0
	}
	return c.BeAtPct / 100, c.BeBufPct / 100
}

// beCueFor returns the 保本位提示 fraction (notify only, never touches TP/SL).
func (s *Store) beCueFor(name string, bookDefault float64) float64 {
	c := s.StratConfigOf(name)
	if _, ok := s.stratCfg[name]; !ok && c.BeCuePct == 0 {
		return bookDefault // 沒有覆寫過就沿用書本身的設定
	}
	return c.BeCuePct / 100
}

// stratKeyOf maps a DB book name to its 開關/設定 key. Family legs (布乖v2 的兩腿)
// share one key, so notifications and config resolve to the same strategy.
func stratKeyOf(book string) string {
	switch book {
	case "orderblockv2_4h": // 太陽 的 4h 週期併回主 key(1h 週期的 book 名就是 orderblockv2)
		return "orderblockv2"
	}
	return book
}

// notifyOn reports whether a strategy should send a given notification kind.
func (s *Store) notifyOn(book, kind string) bool {
	c := s.StratConfigOf(stratKeyOf(book))
	switch kind {
	case "open":
		return c.NotifyOpen
	case "close":
		return c.NotifyClose
	case "tp":
		return c.NotifyTP
	case "be":
		return c.NotifyBE
	}
	return false
}

// StrategyStates returns every strategy's on/off state + config for the admin panel.
func (s *Store) StrategyStates() []StrategyState {
	s.stratMu.RLock()
	defer s.stratMu.RUnlock()
	out := make([]StrategyState, 0, len(allStrategies))
	for _, n := range allStrategies {
		out = append(out, StrategyState{Name: n, Label: bookLabel(n), Enabled: !s.stratOff[n], StratCfg: s.stratCfgLocked(n)})
	}
	return out
}

// StratMeta is the public (non-admin) view of a strategy's config: just what the
// strategy pages render — 類型 tags and the risk-warning flag.
type StratMeta struct {
	Tags        []string `json:"tags"`
	ShowRisk    bool     `json:"show_risk"`
	MktFilter   bool     `json:"mkt_filter"`   // 是否對此策略啟用「大盤過濾」(策略頁顯示用)
	StockFilter bool     `json:"stock_filter"` // 是否啟用「股票代幣過濾」
}

// StrategyMeta returns name → public meta for every strategy, for the frontend to
// render 策略類型 and the 風控警語 without exposing the admin-only fields.
func (s *Store) StrategyMeta() map[string]StratMeta {
	s.stratMu.RLock()
	defer s.stratMu.RUnlock()
	out := make(map[string]StratMeta, len(allStrategies))
	for _, n := range allStrategies {
		c := s.stratCfgLocked(n)
		out[n] = StratMeta{Tags: c.Tags, ShowRisk: c.ShowRisk, MktFilter: c.MktFilter, StockFilter: c.StockFilter}
	}
	return out
}

// ManualExit force-closes an open trade (by id) in any strategy at the live price,
// recorded as 動能衰弱 (momdead). Returns false if no matching open trade. 銀河's own
// 逾時 exit (ManualCloseEMA) is separate; this covers every other book.
func (s *Store) ManualExit(book, id string) bool {
	px := s.livePrices()
	now := time.Now()
	closeIn := func(trades []*PaperTrade) *PaperTrade {
		for _, tr := range trades {
			if tr.ID == id && tr.Status == "open" {
				exit := px[tr.Coin]
				if exit <= 0 {
					exit = tr.Cur
				}
				if exit <= 0 {
					exit = tr.Entry
				}
				// outcome "manual" = 手動平倉。舊資料寫的是 "momdead"(當時借用了
				// 動能衰弱這個代碼),顯示層把它當同義字處理,所以歷史單子也會正確。
				closeTrade(tr, exit, "manual", now) // blends any realized 分批 tranches
				return tr
			}
		}
		return nil
	}
	var done *PaperTrade
	dbBook := book // 家族的 DB book 名 != 開關 key,需記住實際那一腿
	switch book {
	case "main", "gamble":
		s.paperMu.Lock()
		b := s.paperMain
		if book == "gamble" {
			b = s.paperGamble
		}
		done = closeIn(b.trades)
		s.paperMu.Unlock()
	case "bollema":
		s.bollEMABook.mu.Lock()
		done = closeIn(s.bollEMABook.trades)
		s.bollEMABook.mu.Unlock()
	case "pulsarv3":
		s.pulsarV3Book.mu.Lock()
		done = closeIn(s.pulsarV3Book.trades)
		s.pulsarV3Book.mu.Unlock()
	case "pulsarv12":
		s.pulsarV12Book.mu.Lock()
		done = closeIn(s.pulsarV12Book.trades)
		s.pulsarV12Book.mu.Unlock()
	case "pulsarv13":
		s.pulsarV13Book.mu.Lock()
		done = closeIn(s.pulsarV13Book.trades)
		s.pulsarV13Book.mu.Unlock()
	case "pulsarv14":
		s.pulsarV14Book.mu.Lock()
		done = closeIn(s.pulsarV14Book.trades)
		s.pulsarV14Book.mu.Unlock()
	case "donchian":
		s.donchianBook.mu.Lock()
		done = closeIn(s.donchianBook.trades)
		s.donchianBook.mu.Unlock()
	case "donchianv2":
		s.donchianV2Book.mu.Lock()
		done = closeIn(s.donchianV2Book.trades)
		s.donchianV2Book.mu.Unlock()
	case "donchianv3":
		s.donchianV3Book.mu.Lock()
		done = closeIn(s.donchianV3Book.trades)
		s.donchianV3Book.mu.Unlock()
	case "donchianv4":
		s.donchianV4Book.mu.Lock()
		done = closeIn(s.donchianV4Book.trades)
		s.donchianV4Book.mu.Unlock()
	case "donchianv5":
		s.donchianV5Book.mu.Lock()
		done = closeIn(s.donchianV5Book.trades)
		s.donchianV5Book.mu.Unlock()
	case "donchianv6":
		s.donchianV6Book.mu.Lock()
		done = closeIn(s.donchianV6Book.trades)
		s.donchianV6Book.mu.Unlock()
	case "donchianv7":
		s.donchianV7Book.mu.Lock()
		done = closeIn(s.donchianV7Book.trades)
		s.donchianV7Book.mu.Unlock()
	case "donchianv8":
		s.donchianV8Book.mu.Lock()
		done = closeIn(s.donchianV8Book.trades)
		s.donchianV8Book.mu.Unlock()
	case "donchianv9":
		s.donchianV9Book.mu.Lock()
		done = closeIn(s.donchianV9Book.trades)
		s.donchianV9Book.mu.Unlock()
	case "donchianv10":
		s.donchianV10Book.mu.Lock()
		done = closeIn(s.donchianV10Book.trades)
		s.donchianV10Book.mu.Unlock()
	case "volbrk":
		s.volBrkBook.mu.Lock()
		done = closeIn(s.volBrkBook.trades)
		s.volBrkBook.mu.Unlock()
	case "volbrkv2":
		s.volBrkV2Book.mu.Lock()
		done = closeIn(s.volBrkV2Book.trades)
		s.volBrkV2Book.mu.Unlock()
	case "newsalpha":
		s.newsBook.mu.Lock()
		done = closeIn(s.newsBook.trades)
		s.newsBook.mu.Unlock()
	case "orderblockv2": // 兩本都找(太陽 1h/4h)
		books := s.smcV2Books
		for _, b := range books {
			b.mu.Lock()
			if tr := closeIn(b.trades); tr != nil {
				done, dbBook = tr, b.name
			}
			b.mu.Unlock()
			if done != nil {
				break
			}
		}
	case "conv":
		s.convMu.Lock()
		done = closeIn(s.convTrades)
		s.convMu.Unlock()
	default:
		return false
	}
	if done == nil {
		return false
	}
	if s.db != nil {
		s.db.upsertTrade(dbBook, done)
	}
	// 手動出場也要通知 —— 對使用者來說這跟自動平倉一樣是「單子關了」,
	// 沒有通知會讓人以為還在場內。銀河的 ManualCloseEMA 本來就有發,這裡補齊其餘策略。
	s.notifyCloseBook(dbBook, done, now, true) // force:手動出場一律通知
	return true
}
