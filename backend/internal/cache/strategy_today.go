package cache

import (
	"sort"
	"time"
)

// strategy_today.go —— 首頁「今日策略 · 表現前三名」彙總。
//
// 純唯讀:重用 strategyHistFull(以「今日午夜→現在」為時間窗)算出各策略今日的
// 平倉統計,依使用者角色可見範圍(TabRole)過濾,最後由呼叫端取前三。
// 不改任何策略/資料採集邏輯,只是把既有 paper_trades 換個角度聚合呈現。

// stratTabKey 把策略「分頁 key」對應到 strategyHistFull 用的 book「策略 key」。
// 兩者多半同名,例外:星軌分頁是 paper,但 book 名是 main。
var stratTabKey = [][2]string{
	{"paper", "main"},
	{"gamble", "gamble"},
	{"emaonly", "emaonly"},
	{"conv", "conv"},
	{"meanrev", "meanrev"},
	{"bollema", "bollema"},
	{"pulsarv3", "pulsarv3"},
	{"pulsarv12", "pulsarv12"},
	{"pulsarv13", "pulsarv13"},
	{"pulsarv14", "pulsarv14"},
	{"donchian", "donchian"},
	{"donchianv2", "donchianv2"},
	{"donchianv3", "donchianv3"},
	{"donchianv4", "donchianv4"},
	{"donchianv5", "donchianv5"},
	{"donchianv6", "donchianv6"},
	{"donchianv7", "donchianv7"},
	{"donchianv8", "donchianv8"},
	{"donchianv9", "donchianv9"},
	{"donchianv10", "donchianv10"},
	{"volbrk", "volbrk"},
	{"volbrkv2", "volbrkv2"},
	{"newsalpha", "newsalpha"},
	{"orderblockv2", "orderblockv2"},
}

// StratTodayRow 是排行榜的一列(對應前端 cmprow)。
type StratTodayRow struct {
	Tab      string  `json:"tab"`
	Label    string  `json:"label"`     // 中文名(來自 tabMeta)
	Tier     string  `json:"tier"`      // 該策略目前的最低可見角色
	TotalPnl float64 `json:"total_pnl"` // 今日累計損益 %(平倉)
	WinRate  float64 `json:"win_rate"`  // 今日勝率 0..100
	Closed   int     `json:"closed"`    // 今日平倉筆數
}

// tabLabel 由 tabMeta 查中文名(查不到回 tab 本身)。
func tabLabel(tab string) string {
	for _, t := range tabMeta {
		if t.tab == tab {
			return t.label
		}
	}
	return tab
}

// StrategyToday 回「今日(本機午夜→現在)已平倉」各策略的表現,依今日累計損益由高到低
// 排序;今日沒有平倉的策略不列入。呼叫端自行取前三。
//
// 績效數字對未登入者也公開(當作導流展示),每列帶最低可見角色 Tier 讓前端標鎖頭;
// 但「僅管理員」可見的觀察書(火星/海王星/脈衝星家族/訂單塊…)不列入前三名——那些是
// 內部實驗策略,不對外展示。用即時 TabRole 判斷,之後若把某本開放給 VIP 就會自動回來。
func (s *Store) StrategyToday() []StratTodayRow {
	if s.db == nil {
		return []StratTodayRow{}
	}
	now := time.Now()
	midnight := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, now.Location())
	winMs := now.UnixMilli() - midnight.UnixMilli()
	if winMs <= 0 {
		return []StratTodayRow{}
	}

	out := []StratTodayRow{}
	for _, tk := range stratTabKey {
		tab, key := tk[0], tk[1]
		tier := s.TabRole(tab)
		if tier == "admin" {
			continue // 僅管理員可見的觀察書不進首頁前三名
		}
		st := s.strategyHistFull(key, winMs, "").stats
		if st.Closed == 0 {
			continue // 今日沒有平倉
		}
		out = append(out, StratTodayRow{
			Tab:      tab,
			Label:    tabLabel(tab),
			Tier:     tier,
			TotalPnl: st.TotalPnl,
			WinRate:  st.WinRate,
			Closed:   st.Closed,
		})
	}
	sort.SliceStable(out, func(i, j int) bool { return out[i].TotalPnl > out[j].TotalPnl })
	return out
}
