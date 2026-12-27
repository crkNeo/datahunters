package cache

import (
	"encoding/json"
	"log"
	"sort"
)

// tabperm.go: admin-editable "which role can see which tab" table.
//
// The frontend hides tabs the caller's role can't reach, but that is cosmetic —
// anyone can call the API directly. So this table is the SINGLE source of truth
// and the API gates on it too (see Server.gateTab). Defaults mirror the roles the
// routes were previously hard-coded with, so an untouched install behaves exactly
// as before.

// TabDef describes one configurable tab for the admin UI.
type TabDef struct {
	Tab    string `json:"tab"`    // frontend mainTab key
	Label  string `json:"label"`  // 中文名
	Role   string `json:"role"`   // 目前生效的最低角色
	Kind   string `json:"kind"`   // 目前生效的類型:info(資訊)/ signal(訊號)
	Locked bool   `json:"locked"` // true: 不允許調整(管理功能)
}

// tabMeta is the canonical tab list: order shown in the admin UI, display label,
// and the default minimum role (= what the code used before this table existed).
var tabMeta = []struct {
	tab, label, def string
	locked          bool
}{
	// 公開
	// tab 名稱必須與前端的 mainTab 值一致(例如「幣種一覽」是 list 不是 coins,
	// 「清算」是 flow 不是 liq),否則前端查不到、會退回備援值。
	{"ranking", "綜合排行", "public", false},
	{"list", "幣種一覽", "public", false},
	{"heatmap", "市場熱力圖", "public", false},
	{"events", "財經事件", "public", false},
	{"flow", "清算", "public", false},
	{"capital", "資金流向", "public", false},
	{"upbit", "Upbit 公告", "public", false},
	{"news", "市場快訊", "public", false},
	{"funding", "資金費率", "public", false},
	{"unlock", "代幣解鎖", "public", false},
	{"sectors", "板塊強弱", "public", false},
	{"robinhood", "Robinhood", "public", false},
	{"whales", "名人動向", "public", false},
	{"articles", "文章專欄", "public", false},
	// 會員
	{"oi", "OI 儀表板", "member", false},
	{"signals", "多空推薦", "member", false},
	{"radar", "爆發雷達", "member", false},
	{"scorelog", "訊號紀錄", "member", false},
	// VIP
	{"paper", "星軌", "vip", false},
	{"emaonly", "銀河", "vip", false},
	{"conv", "冥王星", "vip", false},
	{"sr", "支撐壓力", "vip", false},
	{"ema200", "EMA200 穿越", "vip", false},
	{"pulsarv12", "脈衝星", "vip", false}, // 2026-12-04:脈衝星v12 升上 VIP,更名為「脈衝星」
	// 策略觀察書(預設管理員,可視需要開放給 VIP)
	{"gamble", "超新星", "admin", false},
	{"bollema", "海王星", "admin", false},
	{"srmtf", "反轉訊號", "admin", false},
	{"surge", "爆量脈搏", "admin", false},
	{"pulsarv3", "脈衝星v3", "admin", false},     // 2026-12-04:原 VIP「脈衝星」撤回管理員區,更名為「脈衝星v3」
	{"pulsarv13", "脈衝星v13", "admin", false},   // v3 訊號只做跌深強勢反彈,0.75R 全出
	{"pulsarv14", "脈衝星v14", "admin", false},   // v3 訊號 + BTC 24h 跌 + RSI 沒過熱,1.5R 全出
	{"donchian", "唐奇安", "admin", false},       // 長通道突破(1h,多空)
	{"donchianv2", "唐奇安v2", "admin", false},   // 唐奇安 + 吊燈停利 3×ATR
	{"donchianv3", "唐奇安v3", "admin", false},   // 前 30、336 根 + 通道寬度;24 根通道 + 吊燈 4×ATR
	{"donchianv4", "唐奇安v4", "admin", false},   // v2 + 進場濾網 + 漸進鎖利
	{"donchianv5", "唐奇安v5", "admin", false},   // v2 + 進場二選一 + 漸進鎖利
	{"donchianv6", "唐奇安v6", "admin", false},   // v2 + 停損上限 10% + v6 鎖利
	{"donchianv7", "唐奇安v7", "admin", false},   // v6 + 散戶擠同邊不進
	{"donchianv8", "唐奇安v8", "admin", false},   // v6 + 提早保護
	{"donchianv9", "唐奇安v9", "admin", false},   // v8 + 盤整夠窄才進
	{"donchianv10", "唐奇安v10", "admin", false}, // v8 + 大盤一起漲時不做多
	{"volbrk", "波動突破", "admin", false},        // 日內波動率突破(只做多,換日平倉)
	{"volbrkv2", "波動突破v2", "admin", false},    // 幣池換日固定 + 20% 止盈
	{"newsalpha", "消息雷達", "admin", false},     // 消息面 / 資訊落差:事件流 + 價格反應統計 + 模擬單
	{"patterns", "型態掃描", "admin", false},      // 成交額前 200 幣的 1H 經典型態相似度
	{"orderblockv2", "太陽", "admin", false},    // 原訂單塊v2(SMC 訂單塊 + 斐波深回撤)
	{"polyscout", "聰明錢共識", "admin", false},    // Polymarket CRYPTO 一致性篩選(管理員)
	{"walls", "掛單牆", "admin", false},          // 成交額前 200 幣的訂單簿大掛單(幣安 WS + OKX 補 BTC/ETH)
	// 管理功能:永遠鎖在 admin,不開放調整
	{"admin", "管理後台", "admin", true},
	{"referral", "推廣管理", "admin", true},
}

// validRoles is the allowed set for a tab's minimum role.
var validRoles = map[string]bool{"public": true, "member": true, "vip": true, "admin": true}

// tabDefaultKind seeds each tab's type. Anything not listed defaults to "info"
// (資訊); listed tabs are "signal" (訊號). Admin can override per tab, same as role.
var tabDefaultKind = map[string]string{
	"signals": "signal", "radar": "signal", "scorelog": "signal",
	"paper": "signal", "gamble": "signal", "emaonly": "signal", "conv": "signal",
	"bollema": "signal",
	"srmtf":   "signal",
	"surge":   "signal", "pulsarv3": "signal", "pulsarv12": "signal", "pulsarv13": "signal", "pulsarv14": "signal", "donchian": "signal", "donchianv2": "signal", "donchianv3": "signal", "donchianv4": "signal", "donchianv5": "signal", "donchianv6": "signal", "donchianv7": "signal", "donchianv8": "signal", "donchianv9": "signal", "donchianv10": "signal", "volbrk": "signal", "volbrkv2": "signal",
	"newsalpha":    "signal",
	"orderblockv2": "signal",
}

// validKinds is the allowed set for a tab's type.
var validKinds = map[string]bool{"info": true, "signal": true}

// loadTabPerms restores the admin overrides at startup.
func (s *Store) loadTabPerms() {
	m := map[string]string{}
	if s.db != nil {
		if raw := s.db.getConfig("tab_perms"); raw != "" {
			if err := json.Unmarshal([]byte(raw), &m); err != nil {
				log.Printf("tab_perms: bad json, using defaults: %v", err)
				m = map[string]string{}
			}
		}
	}
	// 2026-12-04 一次性:脈衝星v3 撤回管理員、脈衝星v12 升 VIP —— 清掉這兩個分頁舊的後台權限設定,
	// 讓新的預設值生效(之後在後台怎麼調都照後台)。
	if s.db != nil && s.db.getConfig("tabperm_mig_pulsar_20261204") == "" {
		_, a := m["pulsarv3"]
		_, b := m["pulsarv12"]
		if a || b {
			delete(m, "pulsarv3")
			delete(m, "pulsarv12")
			if blob, err := json.Marshal(m); err == nil {
				s.db.setConfig("tab_perms", string(blob))
			}
			log.Printf("tab_perms: 清掉 pulsarv3 / pulsarv12 的舊權限設定(脈衝星v3 撤回管理員、v12 升 VIP)")
		}
		s.db.setConfig("tabperm_mig_pulsar_20261204", "1")
	}
	s.tabMu.Lock()
	s.tabPerms = m
	s.tabMu.Unlock()
}

// loadTabKinds restores the admin type overrides at startup.
func (s *Store) loadTabKinds() {
	m := map[string]string{}
	if s.db != nil {
		if raw := s.db.getConfig("tab_kinds"); raw != "" {
			if err := json.Unmarshal([]byte(raw), &m); err != nil {
				log.Printf("tab_kinds: bad json, using defaults: %v", err)
				m = map[string]string{}
			}
		}
	}
	s.tabMu.Lock()
	s.tabKinds = m
	s.tabMu.Unlock()
}

// TabKind returns a tab's effective type (info/signal): admin override, else the
// seeded default, else "info".
func (s *Store) TabKind(tab string) string {
	s.tabMu.RLock()
	k, ok := s.tabKinds[tab]
	s.tabMu.RUnlock()
	if ok && validKinds[k] {
		return k
	}
	if d, ok := tabDefaultKind[tab]; ok {
		return d
	}
	return "info"
}

// SetTabKind applies an admin type change. Locked tabs and unknown kinds rejected.
func (s *Store) SetTabKind(tab, kind string) bool {
	if !validKinds[kind] {
		return false
	}
	found := false
	for _, t := range tabMeta {
		if t.tab == tab {
			if t.locked {
				return false // 管理功能不參與資訊/訊號分類
			}
			found = true
			break
		}
	}
	if !found {
		return false
	}
	s.tabMu.Lock()
	s.tabKinds[tab] = kind
	blob, err := json.Marshal(s.tabKinds)
	s.tabMu.Unlock()
	if err == nil && s.db != nil {
		s.db.setConfig("tab_kinds", string(blob))
	}
	return true
}

// VisibleTabKinds returns the tab→type map the frontend nav needs.
func (s *Store) VisibleTabKinds() map[string]string {
	out := make(map[string]string, len(tabMeta))
	for _, t := range tabMeta {
		out[t.tab] = s.TabKind(t.tab)
	}
	return out
}

// TabRole returns a tab's effective minimum role. Unknown tabs are treated as
// admin-only: a new tab is invisible until it's added to tabMeta, which fails
// closed rather than leaking it to everyone.
func (s *Store) TabRole(tab string) string {
	for _, t := range tabMeta {
		if t.tab != tab {
			continue
		}
		if t.locked {
			return t.def
		}
		s.tabMu.RLock()
		r, ok := s.tabPerms[tab]
		s.tabMu.RUnlock()
		if ok && validRoles[r] {
			return r
		}
		return t.def
	}
	return "admin"
}

// SetTabRole applies an admin change. Locked tabs and unknown roles are rejected.
func (s *Store) SetTabRole(tab, role string) bool {
	if !validRoles[role] {
		return false
	}
	found := false
	for _, t := range tabMeta {
		if t.tab == tab {
			if t.locked {
				return false // 管理功能不可降級
			}
			found = true
			break
		}
	}
	if !found {
		return false
	}
	s.tabMu.Lock()
	s.tabPerms[tab] = role
	blob, err := json.Marshal(s.tabPerms)
	s.tabMu.Unlock()
	if err == nil && s.db != nil {
		s.db.setConfig("tab_perms", string(blob))
	}
	return true
}

// TabPerms returns the full table for the admin UI (canonical order).
func (s *Store) TabPerms() []TabDef {
	out := make([]TabDef, 0, len(tabMeta))
	for _, t := range tabMeta {
		out = append(out, TabDef{Tab: t.tab, Label: t.label, Role: s.TabRole(t.tab), Kind: s.TabKind(t.tab), Locked: t.locked})
	}
	return out
}

// VisibleTabs returns the tab→minRole map the frontend needs to decide what to
// render. Public data: it reveals which tabs exist and what they require, not
// their contents.
func (s *Store) VisibleTabs() map[string]string {
	out := make(map[string]string, len(tabMeta))
	for _, t := range tabMeta {
		out[t.tab] = s.TabRole(t.tab)
	}
	return out
}

// tabOfRoute maps an API path to the tab that governs it, so one table drives
// both the nav and the API gate. Keep in sync with Routes().
var tabOfRoute = map[string]string{
	"/api/oi-cache": "oi", "/api/signals": "signals", "/api/radar": "radar",
	"/api/scorelog": "scorelog", "/api/klines": "oi",
	"/api/paper": "paper", "/api/gamble": "gamble", "/api/ema-only": "emaonly",
	"/api/conv": "conv", "/api/sr": "sr", "/api/ema200": "ema200", "/api/ema200-history": "ema200", "/api/whales": "whales",
	"/api/admin/bollema": "bollema",
	"/api/srmtf":         "srmtf",
	"/api/admin/surge":   "surge", "/api/pulsarv3": "pulsarv3", "/api/pulsarv12": "pulsarv12", "/api/pulsarv13": "pulsarv13", "/api/pulsarv14": "pulsarv14", "/api/patterns": "patterns", "/api/donchian": "donchian", "/api/donchianv2": "donchianv2", "/api/donchianv3": "donchianv3", "/api/donchianv4": "donchianv4", "/api/donchianv5": "donchianv5", "/api/donchianv6": "donchianv6", "/api/donchianv7": "donchianv7", "/api/donchianv8": "donchianv8", "/api/donchianv9": "donchianv9", "/api/donchianv10": "donchianv10", "/api/volbrk": "volbrk", "/api/volbrkv2": "volbrkv2",
	"/api/newsalpha": "newsalpha", "/api/newsalpha-events": "newsalpha", "/api/newsalpha-stats": "newsalpha", "/api/newsalpha-book": "newsalpha",
	"/api/orderblockv2": "orderblockv2",
	"/api/walls":        "walls", "/api/walls/history": "walls", "/api/walls/coins": "walls", "/api/walls/cards": "walls",
}

// RouteTabs lists the (route → tab) pairs, sorted, for diagnostics.
func RouteTabs() []string {
	out := make([]string, 0, len(tabOfRoute))
	for k := range tabOfRoute {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}
