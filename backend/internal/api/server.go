package api

import (
	"encoding/csv"
	"encoding/json"
	"fmt"
	"net/http"
	"sort"
	"strconv"
	"strings"
	"time"

	"datahunter/internal/auth"
	"datahunter/internal/cache"
)

type Server struct {
	store  *cache.Store
	secret string // token-signing secret

	loginRL    *rateLimiter // brute-force guard: per IP+username
	registerRL *rateLimiter // disk-fill guard: per IP
}

func NewServer(store *cache.Store, secret string) *Server {
	return &Server{
		store:      store,
		secret:     secret,
		loginRL:    newRateLimiter(5, time.Minute),    // 5 attempts / min / (ip+acct)
		registerRL: newRateLimiter(3, 10*time.Minute), // 3 registrations / 10 min / ip
	}
}

// roleOf extracts the caller's role from the Bearer token, then confirms it
// against the LIVE DB (token is only a hint): a banned/pending/deleted user, or
// one whose role changed, takes effect immediately rather than at token expiry.
func (s *Server) roleOf(r *http.Request) string {
	h := r.Header.Get("Authorization")
	if !strings.HasPrefix(h, "Bearer ") {
		return auth.RolePublic
	}
	user, _, err := auth.ParseToken(strings.TrimPrefix(h, "Bearer "), s.secret)
	if err != nil {
		return auth.RolePublic
	}
	role, status, ok := s.store.LiveRoleStatus(user)
	if !ok || status != "active" {
		return auth.RolePublic // banned / pending / removed → no access
	}
	return role
}

// userOf returns the caller's username from a valid token ("" otherwise).
func (s *Server) userOf(r *http.Request) string {
	u, _, err := auth.ParseToken(strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer "), s.secret)
	if err != nil {
		return ""
	}
	return u
}

// gate wraps a handler with a minimum-role requirement.
func (s *Server) gate(min string, h http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if !auth.AtLeast(s.roleOf(r), min) {
			http.Error(w, "forbidden", http.StatusForbidden)
			return
		}
		h(w, r)
	}
}

// gateTab is gate() for endpoints whose required role is admin-configurable
// (cache/tabperm.go). Hiding a tab in the UI is cosmetic — the caller can still
// hit the API — so the same table has to gate the data, resolved per request so
// an admin change takes effect immediately.
func (s *Server) gateTab(tab string, h http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if !auth.AtLeast(s.roleOf(r), s.store.TabRole(tab)) {
			http.Error(w, "forbidden", http.StatusForbidden)
			return
		}
		h(w, r)
	}
}

func (s *Server) Routes() http.Handler {
	mux := http.NewServeMux()
	// VIP 不再直接出現在這裡:所有 VIP 路由都改走 gateTab(角色由後台設定決定)
	P, M, A := auth.RolePublic, auth.RoleMember, auth.RoleAdmin

	// auth
	mux.HandleFunc("/api/auth/login", s.handleLogin)
	mux.HandleFunc("/api/auth/register", s.handleRegister)
	mux.HandleFunc("/api/auth/me", s.handleMe)
	mux.HandleFunc("/api/admin/users", s.gate(A, s.handleAdminUsers))
	mux.HandleFunc("/api/admin/reset-pw", s.gate(A, s.handleAdminResetPw)) // 管理員重置某用戶密碼(回傳新密碼)
	mux.HandleFunc("/api/auth/change-pw", s.gate(M, s.handleChangePw))     // 用戶自行修改密碼(需舊密碼)

	// uploaded images (asset proofs, article images, logo, QR), read-only.
	// noDirListing: Go's FileServer would otherwise render an index for
	// /uploads/proofs/ etc., letting anyone enumerate member asset proofs.
	mux.Handle("/uploads/", http.StripPrefix("/uploads/", noDirListing(http.FileServer(http.Dir(uploadDir)))))

	// 內容分頁:預設公開,但角色一樣由「標籤權限」決定 —— 管理員把某個公開分頁
	// 調高成會員/VIP 時,API 必須跟著擋,否則只是在導覽列藏起來而已。
	mux.HandleFunc("/api/ranking", s.gateTab("ranking", s.handleRanking))
	mux.HandleFunc("/api/events", s.gateTab("events", s.handleEvents))
	mux.HandleFunc("/api/liquidations", s.gateTab("flow", s.handleLiquidations))
	mux.HandleFunc("/api/liquidations/heat", s.gateTab("flow", s.handleLiqHeat))
	mux.HandleFunc("/api/upbit", s.gateTab("upbit", s.handleUpbit))               // Upbit announcements (zh-TW)
	mux.HandleFunc("/api/news", s.gateTab("news", s.handleNews))                  // GDELT market headlines (zh-TW)
	mux.HandleFunc("/api/funding", s.gateTab("funding", s.handleFunding))         // OKX funding-rate board
	mux.HandleFunc("/api/unlock", s.gateTab("unlock", s.handleUnlock))            // DefiLlama token-unlock board
	mux.HandleFunc("/api/robinhood", s.gateTab("robinhood", s.handleRobinhood))   // Robinhood 上架 board
	mux.HandleFunc("/api/sectors", s.gateTab("sectors", s.handleSectors))         // 板塊強弱/輪動(每整點)
	mux.HandleFunc("/api/whales", s.gateTab("whales", s.handleWhales))            // 名人動向(Hyperliquid 即時倉位)
	mux.HandleFunc("/api/admin/whale-push", s.gate(A, s.handleWhalePush))         // 名人動向推播開關(預設關)
	mux.HandleFunc("/api/etf", s.gateTab("capital", s.handleETF))                 // 現貨 ETF 每日淨流(Farside)
	mux.HandleFunc("/api/stablecoins", s.gateTab("capital", s.handleStablecoins)) // 穩定幣供給/資金流(DefiLlama)

	// 基礎設施 / 首頁共用資料,不屬於任何分頁,固定公開
	mux.HandleFunc("/api/home", s.gate(P, s.handleHome))
	mux.HandleFunc("/api/risk", s.gate(P, s.handleRisk))
	mux.HandleFunc("/api/market-ai", s.gate(P, s.handleMarketAI))            // 首頁整點大盤分析橫幅
	mux.HandleFunc("/api/strategy-today", s.gate(P, s.handleStrategyToday))  // 首頁「今日策略前三名」(依角色可見範圍)
	mux.HandleFunc("/api/strat-teaser", s.gate(M, s.handleStratTeaser))      // VIP 策略免費牆:會員可見進行中持倉精簡預覽
	mux.HandleFunc("/api/strat-meta", s.gate(P, s.handleStratMeta))          // 各策略類型標籤 + 風控警語旗標
	mux.HandleFunc("/api/tab-perms", s.gate(P, s.handleTabPerms))            // 各分頁所需最低身分(給前端決定顯示哪些)
	mux.HandleFunc("/api/tab-kinds", s.gate(P, s.handleTabKinds))            // 各分頁類型 資訊/訊號(給前端分列)
	mux.HandleFunc("/api/btc-sr", s.gate(P, s.handleBTCSR))                  // BTC 支撐壓力(戰場城牆用;全幣種 SR 仍為 VIP)
	mux.HandleFunc("/api/config", s.gate(P, s.handleConfig))                 // logo / social / QR
	mux.HandleFunc("/api/notice", s.gate(M, s.handleNotice))                 // login 公告彈窗 (members)
	mux.HandleFunc("/api/articles", s.gateTab("articles", s.handleArticles)) // column list
	mux.HandleFunc("/api/articles/", s.gate(P, s.handleArticleOne))

	// admin content management
	mux.HandleFunc("/api/admin/config", s.gate(A, s.handleAdminConfig))
	mux.HandleFunc("/api/admin/notice", s.gate(A, s.handleAdminNotice)) // 設定登入公告彈窗
	mux.HandleFunc("/api/admin/upload", s.gate(A, s.handleAdminUpload))
	mux.HandleFunc("/api/admin/articles", s.gate(A, s.handleAdminArticles))
	mux.HandleFunc("/api/admin/article-pin", s.gate(A, s.handleAdminArticlePin))  // 置頂/取消置頂
	mux.HandleFunc("/api/admin/export", s.gate(A, s.handleExport))                // strategy trades → CSV
	mux.HandleFunc("/api/admin/push-test", s.gate(A, s.handlePushTest))           // fire a test Web Push
	mux.HandleFunc("/api/admin/push-broadcast", s.gate(A, s.handlePushBroadcast)) // targeted group push
	mux.HandleFunc("/api/admin/push-reset", s.gate(A, s.handlePushReset))         // regen VAPID keys + clear subs
	mux.HandleFunc("/api/admin/ema-close", s.gate(A, s.handleEMAClose))           // 銀河: 手動出場 (admin-only)
	mux.HandleFunc("/api/admin/manual-exit", s.gate(A, s.handleManualExit))       // 各策略手動出場(動能衰弱)
	mux.HandleFunc("/api/admin/strat-states", s.gate(A, s.handleStratStates))     // 策略開關狀態
	mux.HandleFunc("/api/admin/strat-toggle", s.gate(A, s.handleStratToggle))     // 開/關某策略進場
	mux.HandleFunc("/api/admin/strat-config", s.gate(A, s.handleStratConfig))     // 策略設定(類型/風控/止損上限/保本/分批)
	mux.HandleFunc("/api/admin/tab-perms", s.gate(A, s.handleAdminTabPerms))      // 各身分組可見標籤(GET 列表 / POST 修改)
	mux.HandleFunc("/api/admin/polyscout", s.gate(A, s.handlePolyscout))          // 跟單篩選 · 聰明錢共識(AI 彙整前 20 名)
	mux.HandleFunc("/api/admin/polyscout-push", s.gate(A, s.handlePolyscoutPush)) // 共識推播開關(預設關閉)
	// 策略頁:角色改由「標籤權限」決定(預設 冥王星=VIP、其餘觀察書=管理員),
	// 這樣後台可以把某一本策略開放給 VIP 而不必改程式。
	mux.HandleFunc("/api/conv", s.gateTab("conv", s.handleConv))                         // 冥王星 (動態ATR均線收斂 4H)
	mux.HandleFunc("/api/srmtf", s.gateTab("srmtf", s.handleSRMTF))                      // 多週期支壓 (1H+4H 提示)
	mux.HandleFunc("/api/admin/surge", s.gateTab("surge", s.handleSurge))                // 爆量脈搏面板
	mux.HandleFunc("/api/pulsarv3", s.gateTab("pulsarv3", s.handlePulsarV3))             // 脈衝星v3(admin;2026-12-04 從 VIP 撤回)
	mux.HandleFunc("/api/pulsarv12", s.gateTab("pulsarv12", s.handlePulsarV12))          // 脈衝星(VIP;原 v12,盤中即進)
	mux.HandleFunc("/api/pulsarv13", s.gateTab("pulsarv13", s.handlePulsarV13))          // 脈衝星v13 (跌深強勢反彈,0.75R 全出)
	mux.HandleFunc("/api/pulsarv14", s.gateTab("pulsarv14", s.handlePulsarV14))          // 脈衝星v14 (BTC 偏弱 + RSI 沒過熱,1.5R 全出)
	mux.HandleFunc("/api/donchianv2", s.gateTab("donchianv2", s.handleDonchianV2))       // 唐奇安v2(+ 吊燈停利)
	mux.HandleFunc("/api/donchianv3", s.gateTab("donchianv3", s.handleDonchianV3))       // 唐奇安v3(前 30、336 根 + 通道寬度)
	mux.HandleFunc("/api/donchianv4", s.gateTab("donchianv4", s.handleDonchianV4))       // 唐奇安v4(v2 + 進場濾網 + 漸進鎖利)
	mux.HandleFunc("/api/donchianv5", s.gateTab("donchianv5", s.handleDonchianV5))       // 唐奇安v5(v2 + 進場二選一 + 漸進鎖利)
	mux.HandleFunc("/api/donchianv6", s.gateTab("donchianv6", s.handleDonchianV6))       // 唐奇安v6(v2 + 停損上限 10% + v6 鎖利)
	mux.HandleFunc("/api/donchianv7", s.gateTab("donchianv7", s.handleDonchianV7))       // 唐奇安v7(v6 + 散戶擠同邊不進)
	mux.HandleFunc("/api/donchianv8", s.gateTab("donchianv8", s.handleDonchianV8))       // 唐奇安v8(v6 + 提早保護)
	mux.HandleFunc("/api/donchianv9", s.gateTab("donchianv9", s.handleDonchianV9))       // 唐奇安v9(v8 + 盤整夠窄才進)
	mux.HandleFunc("/api/donchianv10", s.gateTab("donchianv10", s.handleDonchianV10))    // 唐奇安v10(v8 + 大盤一起漲時不做多)
	mux.HandleFunc("/api/donchian", s.gateTab("donchian", s.handleDonchian))             // 唐奇安長通道突破
	mux.HandleFunc("/api/volbrk", s.gateTab("volbrk", s.handleVolBrk))                   // 波動突破
	mux.HandleFunc("/api/volbrkv2", s.gateTab("volbrkv2", s.handleVolBrkV2))             // 波動突破v2
	mux.HandleFunc("/api/orderblockv2", s.gateTab("orderblockv2", s.handleOrderBlockV2)) // 太陽(原訂單塊v2,SMC 訂單塊 + 斐波 0-0.236,1h/4h)
	mux.HandleFunc("/api/strat-history", s.handleStratHistory)                           // 策略「已結束」DB 分頁(依 book 動態鑑權)
	mux.HandleFunc("/api/scorelog-history", s.gate(M, s.handleScoreLogHistory))          // 訊號紀錄 DB 分頁
	mux.HandleFunc("/api/admin/bollema", s.gateTab("bollema", s.handleBollEMA))
	mux.HandleFunc("/api/admin/strat-clear", s.gate(A, s.handleStratClear))           // 清空某策略模擬單
	mux.HandleFunc("/api/admin/newsalpha-delete", s.gate(A, s.handleNewsAlphaDelete)) // 消息雷達:刪除單筆事件
	mux.HandleFunc("/api/admin/newsalpha-clear", s.gate(A, s.handleNewsAlphaClear))   // 消息雷達:清除全部事件

	// 以下路由的角色由「標籤權限」設定決定(預設值同原本寫死的角色),
	// 管理員在後台調整後立即生效 — 前端隱藏分頁只是外觀,這裡才是真正的門。
	mux.HandleFunc("/api/oi-cache", s.gateTab("oi", s.handleOICache))
	mux.HandleFunc("/api/signals", s.gateTab("signals", s.handleSignals))
	mux.HandleFunc("/api/radar", s.gateTab("radar", s.handleRadar))
	mux.HandleFunc("/api/scorelog", s.gateTab("scorelog", s.handleScoreLog))
	mux.HandleFunc("/api/klines", s.gateTab("oi", s.handleKlines))
	// 注意:「幣種一覽」分頁本身是公開的,但個別幣種的詳細資料仍是會員限定 —
	// 兩者不是同一件事,別把這條接到 coins 分頁的權限上。
	mux.HandleFunc("/api/coin/", s.gate(P, s.handleCoinDetail)) // 免費牆:public 只拿 teaser(幣種+方向+評分),完整明細需 member

	// VIP (live entries with TP/SL)
	mux.HandleFunc("/api/paper", s.gateTab("paper", s.handlePaper))
	mux.HandleFunc("/api/gamble", s.gateTab("gamble", s.handleGamble))
	mux.HandleFunc("/api/ema-only", s.gateTab("emaonly", s.handleEMAOnly))
	mux.HandleFunc("/api/sr", s.gateTab("sr", s.handleSR))                            // 支撐壓力監控
	mux.HandleFunc("/api/ema200", s.gateTab("ema200", s.handleEMA200))                // EMA200 穿越監控(4H)
	mux.HandleFunc("/api/ema200-history", s.gateTab("ema200", s.handleEMA200History)) // EMA200 穿越紀錄(DB 分頁)
	// 消息雷達(資訊落差):總覽 / 事件分頁 / 價格反應統計 / 模擬單
	mux.HandleFunc("/api/newsalpha", s.gateTab("newsalpha", s.handleNewsAlpha))
	mux.HandleFunc("/api/patterns", s.gateTab("patterns", s.handlePatterns))      // 型態掃描(?key=型態)
	mux.HandleFunc("/api/walls", s.gateTab("walls", s.handleWalls))               // 掛單牆(頁面設定都帶在參數)
	mux.HandleFunc("/api/walls/history", s.gateTab("walls", s.handleWallHistory)) // 掛單牆回看
	mux.HandleFunc("/api/walls/coins", s.gateTab("walls", s.handleWallCoins))     // 掛單牆:可選的幣(前 200)
	mux.HandleFunc("/api/walls/cards", s.gateTab("walls", s.handleWallCards))     // 掛單牆:最多 6 個幣的圖表資料
	mux.HandleFunc("/api/newsalpha-events", s.gateTab("newsalpha", s.handleNewsAlphaEvents))
	mux.HandleFunc("/api/newsalpha-stats", s.gateTab("newsalpha", s.handleNewsAlphaStats))
	mux.HandleFunc("/api/newsalpha-book", s.gateTab("newsalpha", s.handleNewsAlphaBook))

	// 推薦系統
	mux.HandleFunc("/api/referral", s.gate(M, s.handleReferral))                      // 我的推廣(帳號遮罩)
	mux.HandleFunc("/api/referral/apply", s.gate(M, s.handleReferralApply))           // 申請下一檔獎勵
	mux.HandleFunc("/api/vip/apply", s.gate(M, s.handleVIPApply))                     // 會員申請升級 VIP(上傳兩張證明)
	mux.HandleFunc("/api/vip/status", s.gate(M, s.handleVIPStatus))                   // 會員查自己的 VIP 申請狀態
	mux.HandleFunc("/api/admin/vip-apps", s.gate(A, s.handleAdminVIPApps))            // 後台:所有 VIP 申請
	mux.HandleFunc("/api/admin/vip-review", s.gate(A, s.handleAdminVIPReview))        // 後台:通過/駁回 VIP 申請
	mux.HandleFunc("/api/admin/referrals", s.gate(A, s.handleAdminReferrals))         // 推廣管理:名單 + 申請
	mux.HandleFunc("/api/admin/referral-ok", s.gate(A, s.handleAdminReferralOK))      // 切換「合格」
	mux.HandleFunc("/api/admin/referral-approve", s.gate(A, s.handleAdminRefApprove)) // 審核獎勵:通過
	mux.HandleFunc("/api/admin/referral-of", s.gate(A, s.handleAdminReferralOf))      // 某用戶的推廣名單(全名)
	mux.HandleFunc("/api/admin/merch-stock", s.gate(A, s.handleAdminMerchStock))      // 周邊庫存管理
	mux.HandleFunc("/api/referral/rules", s.gate(M, s.handleRefRules))                // 推廣規則(會員,未發佈回空)
	mux.HandleFunc("/api/admin/referral-rules", s.gate(A, s.handleAdminRefRules))     // 推廣規則:編輯/發佈

	// web push (PWA notifications)
	mux.HandleFunc("/api/push/key", s.gate(M, s.handlePushKey))
	mux.HandleFunc("/api/push/subscribe", s.gate(M, s.handlePushSubscribe))
	mux.HandleFunc("/api/push/prefs", s.gate(M, s.handlePushPrefs)) // 使用者自選推播類型(逐策略/逐項)

	mux.HandleFunc("/healthz", func(w http.ResponseWriter, r *http.Request) { w.Write([]byte("ok")) })
	return cors(mux)
}

// handleLogin: POST {username,password} → {token, role}.
func (s *Server) handleLogin(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "POST only", http.StatusMethodNotAllowed)
		return
	}
	var in struct{ Username, Password string }
	if json.NewDecoder(r.Body).Decode(&in) != nil {
		http.Error(w, "bad body", http.StatusBadRequest)
		return
	}
	if !s.loginRL.allow(clientIP(r) + "|" + in.Username) {
		http.Error(w, "嘗試次數過多,請一分鐘後再試", http.StatusTooManyRequests)
		return
	}
	role, status, ok := s.store.Authenticate(in.Username, in.Password)
	if !ok {
		http.Error(w, "帳號或密碼錯誤", http.StatusUnauthorized)
		return
	}
	switch status {
	case "active":
		// ok
	case "pending":
		http.Error(w, "帳號審核中,請待管理員審核通過後再登入", http.StatusForbidden)
		return
	default: // banned / anything else
		http.Error(w, "帳號已停用,請聯繫管理員", http.StatusForbidden)
		return
	}
	// No idle logout: the session token is effectively permanent (10y). Bans /
	// deletions are still enforced immediately — every request is live-gated
	// against the DB (roleOf) and the SPA re-checks /api/auth/me every 15s.
	// Rotating JWT_SECRET is the "force-logout everyone" switch.
	token := auth.IssueToken(in.Username, role, s.secret, 3650*24*time.Hour)
	writeJSON(w, map[string]any{"token": token, "username": in.Username, "role": role})
}

// handleRegister: multipart self-registration → pending review.
// fields: username, password, uid, exchange (備註), proof (image file).
func (s *Server) handleRegister(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "POST only", http.StatusMethodNotAllowed)
		return
	}
	if !s.registerRL.allow(clientIP(r)) {
		http.Error(w, "註冊過於頻繁,請稍後再試", http.StatusTooManyRequests)
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, maxUploadBytes+512<<10) // image cap + form slack
	if err := r.ParseMultipartForm(maxUploadBytes); err != nil {
		http.Error(w, "圖片過大(上限 3MB)或表單格式錯誤", http.StatusBadRequest)
		return
	}
	username := strings.TrimSpace(r.FormValue("username"))
	password := r.FormValue("password")
	uid := strings.TrimSpace(r.FormValue("uid"))
	exchange := strings.TrimSpace(r.FormValue("exchange"))

	// validate the account BEFORE anything touches the disk, so an invalid /
	// duplicate registration can never leave an orphan proof file behind.
	if err := s.store.PrecheckRegister(username, password); err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}

	proofPath := ""
	if f, hdr, err := r.FormFile("proof"); err == nil {
		defer f.Close()
		if hdr.Size > maxUploadBytes {
			http.Error(w, errImageTooLarge.Error(), http.StatusBadRequest)
			return
		}
		p, err := saveUpload("proofs", username, hdr.Filename, f)
		if err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		proofPath = p
	}
	// 推薦碼:註冊是「唯一」會綁定推薦人的時機。無效的碼在 store 層會被當成沒帶。
	refCode := strings.TrimSpace(r.FormValue("referralCode"))
	if err := s.store.Register(username, password, uid, exchange, proofPath, refCode); err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	s.store.NotifyNewRegister(username, uid, exchange) // alert admins to review
	writeJSON(w, map[string]any{"ok": true, "status": "pending"})
}

// handleVIPApply: 會員上傳入金證明 + 交易量證明兩張圖 → 送出 VIP 升級申請。
func (s *Server) handleVIPApply(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "POST only", http.StatusMethodNotAllowed)
		return
	}
	user := s.userOf(r)
	if user == "" {
		http.Error(w, "未登入", http.StatusUnauthorized)
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, 2*maxUploadBytes+512<<10) // 兩張圖 + 表單餘裕
	if err := r.ParseMultipartForm(2 * maxUploadBytes); err != nil {
		http.Error(w, "圖片過大(每張上限 3MB)或表單格式錯誤", http.StatusBadRequest)
		return
	}
	// 兩張圖各自選填(但至少一張,由 ApplyVIP 把關)。缺檔 → 空字串;有檔但格式/
	// 大小錯 → 回錯。存到 /uploads/vip/。
	saveOne := func(field string) (string, error) {
		f, hdr, err := r.FormFile(field)
		if err != nil {
			return "", nil // 這張沒上傳,略過(不是錯)
		}
		defer f.Close()
		if hdr.Size > maxUploadBytes {
			return "", errImageTooLarge
		}
		return saveUpload("vip", user, hdr.Filename, f)
	}
	deposit, err := saveOne("deposit")
	if err != nil {
		http.Error(w, "入金證明:"+err.Error(), http.StatusBadRequest)
		return
	}
	volume, err := saveOne("volume")
	if err != nil {
		http.Error(w, "交易量證明:"+err.Error(), http.StatusBadRequest)
		return
	}
	if err := s.store.ApplyVIP(user, deposit, volume); err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	writeJSON(w, map[string]any{"ok": true})
}

// handleVIPStatus: 會員查自己的 VIP 申請狀態。
func (s *Server) handleVIPStatus(w http.ResponseWriter, r *http.Request) {
	user := s.userOf(r)
	if user == "" {
		http.Error(w, "未登入", http.StatusUnauthorized)
		return
	}
	writeJSON(w, s.store.VIPStatus(user))
}

// handleAdminVIPApps: 後台列出所有 VIP 申請(含兩張圖 URL)。
func (s *Server) handleAdminVIPApps(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, s.store.VIPApplications())
}

// handleAdminVIPReview: 後台通過/駁回一筆 VIP 申請。POST {id, approve}。
func (s *Server) handleAdminVIPReview(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "POST only", http.StatusMethodNotAllowed)
		return
	}
	var in struct {
		ID      int64 `json:"id"`
		Approve bool  `json:"approve"`
	}
	if json.NewDecoder(r.Body).Decode(&in) != nil || in.ID == 0 {
		http.Error(w, "bad body", http.StatusBadRequest)
		return
	}
	if !s.store.ReviewVIP(in.ID, in.Approve) {
		http.Error(w, "審核失敗(申請不存在或已處理)", http.StatusBadRequest)
		return
	}
	writeJSON(w, map[string]any{"ok": true})
}

// handleMe returns the caller's LIVE role + status (from the DB, not just the
// token) so the frontend can gate on every page load: an expired token → public
// (idle timeout), a banned/pending user → status back so the SPA kicks them out.
func (s *Server) handleMe(w http.ResponseWriter, r *http.Request) {
	h := r.Header.Get("Authorization")
	user, _, err := auth.ParseToken(strings.TrimPrefix(h, "Bearer "), s.secret)
	if !strings.HasPrefix(h, "Bearer ") || err != nil {
		writeJSON(w, map[string]any{"role": auth.RolePublic})
		return
	}
	role, status, ok := s.store.LiveRoleStatus(user)
	if !ok {
		writeJSON(w, map[string]any{"role": auth.RolePublic})
		return
	}
	writeJSON(w, map[string]any{"username": user, "role": role, "status": status, "created": s.store.UserCreated(user)})
}

// handleAdminResetPw (admin): POST {username} → {password}. Sets a fresh random
// password and returns the plaintext ONCE so the admin can hand it to the user.
func (s *Server) handleAdminResetPw(w http.ResponseWriter, r *http.Request) {
	var in struct{ Username string }
	if json.NewDecoder(r.Body).Decode(&in) != nil || strings.TrimSpace(in.Username) == "" {
		http.Error(w, "缺少 username", http.StatusBadRequest)
		return
	}
	pw, ok := s.store.AdminResetPassword(strings.TrimSpace(in.Username))
	if !ok {
		http.Error(w, "使用者不存在或無法重置", http.StatusBadRequest)
		return
	}
	writeJSON(w, map[string]any{"password": pw})
}

// handleChangePw (member+): POST {old, new}. Verifies the caller's current password
// then updates it. The caller is the token's user — you can only change your OWN.
func (s *Server) handleChangePw(w http.ResponseWriter, r *http.Request) {
	user := s.userOf(r)
	if user == "" {
		http.Error(w, "未登入", http.StatusUnauthorized)
		return
	}
	var in struct{ Old, New string }
	if json.NewDecoder(r.Body).Decode(&in) != nil {
		http.Error(w, "bad body", http.StatusBadRequest)
		return
	}
	if len(in.New) < 6 || len(in.New) > 64 {
		http.Error(w, "新密碼長度需 6–64 碼", http.StatusBadRequest)
		return
	}
	if err := s.store.ChangePassword(user, in.Old, in.New); err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	writeJSON(w, map[string]any{"ok": true})
}

// handleAdminUsers: GET lists users; POST creates; PUT sets role/status. Admin only.
func (s *Server) handleAdminUsers(w http.ResponseWriter, r *http.Request) {
	switch r.Method {
	case http.MethodGet:
		writeJSON(w, s.store.Users())
	case http.MethodPost:
		var in struct{ Username, Password, Role, Status string }
		json.NewDecoder(r.Body).Decode(&in)
		if in.Role == "" {
			in.Role = auth.RoleMember
		}
		if in.Status == "" {
			in.Status = "active"
		}
		if err := s.store.CreateUser(in.Username, in.Password, in.Role, in.Status); err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		writeJSON(w, map[string]any{"ok": true})
	case http.MethodPut:
		var in struct{ Username, Role, Status string }
		json.NewDecoder(r.Body).Decode(&in)
		// whitelist the values (a typo like "vp" would silently brick the account)
		// and never let an admin demote/disable THEMSELVES (self-lockout).
		if in.Username == s.userOf(r) {
			http.Error(w, "無法修改自己的權限/狀態", http.StatusBadRequest)
			return
		}
		switch in.Role {
		case auth.RoleMember, auth.RoleVIP, auth.RoleAdmin:
		default:
			http.Error(w, "無效的角色", http.StatusBadRequest)
			return
		}
		switch in.Status {
		case "active", "pending", "banned":
		default:
			http.Error(w, "無效的狀態", http.StatusBadRequest)
			return
		}
		s.store.SetUserRole(in.Username, in.Role, in.Status)
		writeJSON(w, map[string]any{"ok": true})
	case http.MethodDelete:
		u := r.URL.Query().Get("username")
		if u == "" || u == s.userOf(r) { // never delete yourself
			http.Error(w, "無法刪除此帳號", http.StatusBadRequest)
			return
		}
		s.store.DeleteUser(u)
		writeJSON(w, map[string]any{"ok": true})
	default:
		http.Error(w, "method", http.StatusMethodNotAllowed)
	}
}

// handleRanking serves the public long/short Top-10 (scores only, no levels).
func (s *Server) handleRanking(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, s.store.Ranking())
}

func (s *Server) handleOICache(w http.ResponseWriter, r *http.Request) {
	data, updated := s.store.All()
	writeJSON(w, map[string]any{
		"updated_at": updated.Format(time.RFC3339),
		"data":       data,
	})
}

// signal row for the feed-style view
type signalRow struct {
	Coin    string  `json:"coin"`
	Score   int     `json:"score"`
	Bias    string  `json:"bias"`
	Quality string  `json:"quality"`
	OIChg1h float64 `json:"oi_chg_1h"`
	OKXChg  float64 `json:"okx_chg"`
	CVD     float64 `json:"cvd_ratio"`
	Funding float64 `json:"funding_rate"`
}

func (s *Server) handleSignals(w http.ResponseWriter, r *http.Request) {
	data, _ := s.store.All()
	rows := make([]signalRow, 0, len(data))
	for coin, snap := range data {
		// only surface coins with a meaningful score, like the anomaly feed
		if snap.Score > -20 && snap.Score < 20 {
			continue
		}
		rows = append(rows, signalRow{
			Coin: coin, Score: snap.Score, Bias: snap.Bias, Quality: snap.Quality,
			OIChg1h: snap.OIChg1h, OKXChg: snap.OKXChg, CVD: snap.CVDRatio, Funding: snap.Funding,
		})
	}
	sort.Slice(rows, func(i, j int) bool {
		return abs(rows[i].Score) > abs(rows[j].Score)
	})
	writeJSON(w, rows)
}

// handleHome serves the landing-page payload (market, recs, altcoin season).
func (s *Server) handleHome(w http.ResponseWriter, r *http.Request) {
	home, err := s.store.Home()
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadGateway)
		return
	}
	writeJSON(w, home)
}

// handleRadar serves the breakout radar (potential pumps/dumps across market).
func (s *Server) handleRadar(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, s.store.Radar())
}

// handlePaper serves the disciplined paper-trading tracker.
func (s *Server) handlePaper(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, s.store.Paper())
}

// handleGamble serves the loose "gamble" paper-trading tracker.
func (s *Server) handleGamble(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, s.store.Gamble())
}

// handleExport streams a strategy book's full trade history as CSV (admin only).
// ?book=main|gamble|emaonly. A UTF-8 BOM is emitted so Excel opens
// the Chinese/number columns correctly.
func (s *Server) handleExport(w http.ResponseWriter, r *http.Request) {
	book := r.URL.Query().Get("book")
	switch {
	case book == "main", book == "gamble", book == "emaonly", book == "donchian", book == "donchianv2", book == "donchianv3", book == "donchianv4", book == "donchianv5", book == "donchianv6", book == "donchianv7", book == "donchianv8", book == "donchianv9", book == "donchianv10", book == "volbrk", book == "volbrkv2", cache.IsPulsarBook(book):
	default:
		http.Error(w, "unknown book", http.StatusBadRequest)
		return
	}
	trades := s.store.ExportTrades(book)
	fname := fmt.Sprintf("%s-%s.csv", book, time.Now().Format("20060102-150405"))
	w.Header().Set("Content-Type", "text/csv; charset=utf-8")
	w.Header().Set("Content-Disposition", "attachment; filename="+fname)
	w.Write([]byte{0xEF, 0xBB, 0xBF}) // UTF-8 BOM for Excel
	cw := csv.NewWriter(w)
	// 新欄位一律接在原本欄位之後,舊的試算表不受影響。oi/cvd/funding 對脈衝星 = 12h OI% / 6h CVD% / 結算費率;
	// oi_1h 之後是進場因子快照(cache/entrytags.go),目前只有 v3/v12 會記。
	cw.Write([]string{"coin", "dir", "score", "entry", "tp", "sl", "exit", "pnl_pct",
		"status", "outcome", "oi", "cvd", "funding", "open_time", "close_time",
		"book", "id", "tp1", "tp2", "legs", "max_gain",
		"oi_1h", "cvd_1h", "long_acct", "chg_24", "surge_x", "btc_1h", "vol_24",
		"wick_pct", "ema_dist", "bar_atr", "spike_x", "btc_15m",
		"after_1h", "after_2h", "after_4h", "after_8h",
		"ema200_dist", "btc_ema200", "breadth", "after_16h", "after_24h", "max_dd", "peak_ms", "high24_dist", "btc_4h", "btc_24h", "rsi14"})
	// 進場後 1H…24H 的價格漲跌%(脈衝星v12 補到 8H、流星補到 24H;空白 = 還沒補)
	pf := func(v *float64) string {
		if v == nil {
			return ""
		}
		return strconv.FormatFloat(*v, 'f', -1, 64)
	}
	f := func(v float64) string { return strconv.FormatFloat(v, 'f', -1, 64) }
	for _, t := range trades {
		closeT := ""
		if t.CloseTime != nil {
			closeT = t.CloseTime.UTC().Format(time.RFC3339)
		}
		cw.Write([]string{
			t.Coin, t.Dir, strconv.Itoa(t.Score), f(t.Entry), f(t.TP), f(t.SL), f(t.Cur),
			f(t.PnLPct), t.Status, t.Outcome, f(t.OI), f(t.CVD), f(t.Funding),
			t.OpenTime.UTC().Format(time.RFC3339), closeT,
			book, t.ID, f(t.TP1), f(t.TP2), strconv.Itoa(t.Legs), f(t.MaxGain),
			f(t.OI1h), f(t.CVD1h), f(t.LongAcct), f(t.Chg24), f(t.SurgeX), f(t.BTC1h), f(t.Vol24),
			f(t.WickPct), f(t.EMADist), f(t.BarATR), f(t.SpikeX), f(t.BTC15m),
			pf(t.After1h), pf(t.After2h), pf(t.After4h), pf(t.After8h),
			f(t.Ema200Dist), f(t.BtcEma200), f(t.Breadth), pf(t.After16h), pf(t.After24h), f(t.MaxDD), strconv.FormatInt(t.PeakMs, 10), f(t.High24Dist), f(t.BTC4h), f(t.BTC24h), f(t.RSI14),
		})
	}
	cw.Flush()
}

// handleEMAOnly serves the standalone "EMA策略" tracker (1h cross + 15m EMA200).
func (s *Server) handleEMAOnly(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, s.store.EMAOnly())
}

// handleConv serves the 冥王星 (動態ATR均線收斂 4H) strategy tracker. VIP.
func (s *Server) handleConv(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, s.store.ConvState())
}

// handleWhales serves the 名人動向 board: watched addresses' live Hyperliquid
// positions + a diff-based action-event feed.
func (s *Server) handleWhales(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, s.store.WhaleBoard())
}

// handleWhalePush reads (GET) or sets (POST {on:bool}) the 名人動向 push toggle.
func (s *Server) handleWhalePush(w http.ResponseWriter, r *http.Request) {
	if r.Method == http.MethodPost {
		var body struct {
			On bool `json:"on"`
		}
		json.NewDecoder(r.Body).Decode(&body)
		s.store.SetWhalePush(body.On)
	}
	writeJSON(w, map[string]any{"on": s.store.WhalePushEnabled()})
}

// handlePolyscout 回傳「聰明錢共識」彙整(admin):每小時由 PolyConsensusTick 用 AI
// 產生的前 20 名個別看法 + 整體大綱,這裡只讀快取。首份未產出前回空(前端顯示產生中)。
func (s *Server) handlePolyscout(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, s.store.PolyConsensusBoard())
}

// handlePolyscoutPush 讀(GET)或設定(POST {on:bool})聰明錢共識推播開關(預設關閉)。
func (s *Server) handlePolyscoutPush(w http.ResponseWriter, r *http.Request) {
	if r.Method == http.MethodPost {
		var body struct {
			On bool `json:"on"`
		}
		json.NewDecoder(r.Body).Decode(&body)
		s.store.SetPolyPush(body.On)
	}
	writeJSON(w, map[string]any{"on": s.store.PolyPushEnabled()})
}

// ---- 推薦系統 ----

// handleReferral serves 我的推廣 for the caller. Referred account names are masked
// server-side — the full names never leave the box.
func (s *Server) handleReferral(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, s.store.Referral(s.userOf(r)))
}

// handleReferralApply books the caller's next reward tier. 每 10 個合格解鎖一檔,
// 累計不消耗;DB 的 UNIQUE(username,tier) 擋掉重複申請。
func (s *Server) handleReferralApply(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "POST only", http.StatusMethodNotAllowed)
		return
	}
	user := s.userOf(r)
	if user == "" {
		http.Error(w, "未登入", http.StatusUnauthorized)
		return
	}
	kind := strings.TrimSpace(r.FormValue("kind"))
	if kind == "" {
		kind = "usdt" // 舊前端沒帶 kind → 維持原本的 30U 行為
	}
	if err := s.store.ApplyReward(user, kind); err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	writeJSON(w, map[string]any{"ok": true})
}

// handleAdminMerchStock 設定/查詢周邊庫存總量。GET 回傳現況,POST {total} 設定。
func (s *Server) handleAdminMerchStock(w http.ResponseWriter, r *http.Request) {
	if r.Method == http.MethodPost {
		n, err := strconv.Atoi(strings.TrimSpace(r.FormValue("total")))
		if err != nil || n < 0 {
			http.Error(w, "庫存總量必須是 0 或正整數", http.StatusBadRequest)
			return
		}
		if !s.store.SetMerchStock(n) {
			http.Error(w, "設定失敗", http.StatusInternalServerError)
			return
		}
	}
	total, used, left := s.store.MerchStock()
	writeJSON(w, map[string]any{"total": total, "used": used, "left": left})
}

// handleAdminReferrals serves 推廣管理: every member's counts + all applications.
func (s *Server) handleAdminReferrals(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, s.store.ReferralAdmin())
}

// handleAdminReferralOK flips a referred account's 合格 flag. POST {username, ok}.
func (s *Server) handleAdminReferralOK(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "POST only", http.StatusMethodNotAllowed)
		return
	}
	var in struct {
		Username string `json:"username"`
		OK       bool   `json:"ok"`
	}
	if json.NewDecoder(r.Body).Decode(&in) != nil || in.Username == "" {
		http.Error(w, "bad body", http.StatusBadRequest)
		return
	}
	if !s.store.SetRefOK(in.Username, in.OK) {
		http.Error(w, "查無此用戶", http.StatusNotFound)
		return
	}
	writeJSON(w, map[string]any{"ok": true})
}

// handleAdminRefApprove marks a reward application 通過. POST {id}.
// 發放本身是人工的 — this only records the sign-off.
func (s *Server) handleAdminRefApprove(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "POST only", http.StatusMethodNotAllowed)
		return
	}
	var in struct {
		ID int64 `json:"id"`
	}
	if json.NewDecoder(r.Body).Decode(&in) != nil || in.ID == 0 {
		http.Error(w, "bad body", http.StatusBadRequest)
		return
	}
	if !s.store.ApproveReward(in.ID) {
		http.Error(w, "查無此申請或已審核", http.StatusNotFound)
		return
	}
	writeJSON(w, map[string]any{"ok": true})
}

// handleAdminReferralOf serves one user's referral list in FULL (admin drill-down
// from 使用者管理 — names unmasked). GET ?user=xxx
func (s *Server) handleAdminReferralOf(w http.ResponseWriter, r *http.Request) {
	u := strings.TrimSpace(r.URL.Query().Get("user"))
	if u == "" {
		http.Error(w, "missing user", http.StatusBadRequest)
		return
	}
	writeJSON(w, s.store.ReferralOf(u))
}

// handleBollEMA serves the admin-only 布林EMA (4H 突破蓄勢) tracker.
func (s *Server) handleBollEMA(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, s.store.BollEMAState())
}

// handleSurge serves the 爆量脈搏 board (全市場相對爆量斥候, admin-only).
func (s *Server) handleSurge(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, s.store.SurgeBoard())
}

// handlePulsarV3 serves the 脈衝星 (VIP, 原 v3: ATR 自適應 + 追尾 runner) tracker.
func (s *Server) handlePulsarV3(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, s.store.PulsarV3State())
}

// handleDonchian serves the 唐奇安長通道突破 (1h,168 根通道進、12 根通道 / 3×ATR 停損出) tracker.
func (s *Server) handleDonchian(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, s.store.DonchianState())
}

// handleDonchianV2 serves 唐奇安v2(v1 + 吊燈停利 3×ATR).
func (s *Server) handleDonchianV2(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, s.store.DonchianV2State())
}

// handleDonchianV3 serves 唐奇安v3(成交額前 30、336 根突破 + 通道寬度、24 根通道 + 吊燈 4×ATR).
func (s *Server) handleDonchianV3(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, s.store.DonchianV3State())
}

// handleDonchianV4 serves 唐奇安v4(v2 + 進場濾網:突破 K ≤ 2.2×ATR、前 24h ≤ 11%;漸進鎖利).
func (s *Server) handleDonchianV4(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, s.store.DonchianV4State())
}

// handleDonchianV5 serves 唐奇安v5(v2 + 進場:突破 K ≤ 2.5×ATR 或前 72h ≥ 15%;漸進鎖利).
func (s *Server) handleDonchianV5(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, s.store.DonchianV5State())
}

// handleDonchianV6 serves 唐奇安v6(v2 進場;停損上限 10%;鎖利 到 +10% 鎖 +5.5%… / 20% 鎖 55% / 30% 鎖 75%).
func (s *Server) handleDonchianV6(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, s.store.DonchianV6State())
}

// handleDonchianV7 serves 唐奇安v7(v6 + 進場前 24h 散戶多空比往同方向擠就不進).
func (s *Server) handleDonchianV7(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, s.store.DonchianV7State())
}

// handleDonchianV8 serves 唐奇安v8(v6 + 最大獲利到過 +3% / +5% / +8% 就把停損移到 +0.2% / +2% / +4%,收盤後才更新).
func (s *Server) handleDonchianV8(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, s.store.DonchianV8State())
}

// handleDonchianV9 serves 唐奇安v9(v8 + 突破前 7 天通道寬度 ≤ 25% 才進).
func (s *Server) handleDonchianV9(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, s.store.DonchianV9State())
}

// handleDonchianV10 serves 唐奇安v10(v8 + 24h 上漲的幣超過 60% 就不做多).
func (s *Server) handleDonchianV10(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, s.store.DonchianV10State())
}

// handleVolBrk serves the 波動突破 (UTC 日內,觸上緣做多、換日平倉) tracker:今天待觸發的計畫 + 持倉 + 已結束。
func (s *Server) handleVolBrk(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, s.store.VolBrkState())
}

// handleVolBrkV2 serves 波動突破v2(幣池換日固定 + 20% 止盈).
func (s *Server) handleVolBrkV2(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, s.store.VolBrkV2State())
}

// handlePulsarV12 serves the 脈衝星v12 (v3 條件盤中成立即進) tracker.
func (s *Server) handlePulsarV12(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, s.store.PulsarV12State())
}

// handlePulsarV13 serves 脈衝星v13(v3 訊號 + 離 24h 高點 ≥4% + 爆量 ≥3.5x + 高於 EMA20 ≥0.5ATR + BTC 4h 沒漲;0.75R 全出).
func (s *Server) handlePulsarV13(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, s.store.PulsarV13State())
}

// handlePulsarV14 serves 脈衝星v14(v3 訊號 + BTC 前 24h 跌 ≥0.8% + RSI(14) ≤66;1.5R 全出、8h 逾時).
func (s *Server) handlePulsarV14(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, s.store.PulsarV14State())
}

func (s *Server) handleOrderBlockV2(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, s.store.SMCV2State())
}

func atoi(s string) int     { n, _ := strconv.Atoi(strings.TrimSpace(s)); return n }
func atoi64(s string) int64 { n, _ := strconv.ParseInt(strings.TrimSpace(s), 10, 64); return n }
func atof(s string) float64 {
	f, err := strconv.ParseFloat(strings.TrimSpace(s), 64)
	if err != nil || f != f {
		return 0
	}
	return f
}

// handleStratHistory serves one page of a strategy's CLOSED history straight from
// MySQL (unbounded, time-filtered), with stats aggregated over the full range.
// Gated dynamically by the requested strategy's tab role.
func (s *Server) handleStratHistory(w http.ResponseWriter, r *http.Request) {
	book := r.URL.Query().Get("book")
	if book == "" || !cache.IsStrategy(book) {
		http.Error(w, "bad book", http.StatusBadRequest)
		return
	}
	if !auth.AtLeast(s.roleOf(r), s.store.TabRole(book)) {
		http.Error(w, "forbidden", http.StatusForbidden)
		return
	}
	q := r.URL.Query()
	tf := q.Get("tf")
	if tf != "1h" && tf != "4h" {
		tf = "" // 只接受 1h/4h,其餘視為全部
	}
	writeJSON(w, s.store.StrategyHistory(book, atoi64(q.Get("win")), atoi(q.Get("page")), atoi(q.Get("size")), tf))
}

// handleScoreLogHistory serves one page of the 訊號紀錄 (score-cross log) from DB.
func (s *Server) handleScoreLogHistory(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	writeJSON(w, s.store.ScoreLogHistory(atoi64(q.Get("win")), atoi(q.Get("page")), atoi(q.Get("size"))))
}

// handleSRMTF serves the 多週期支壓 (1H+4H 支撐壓力提示) board.
func (s *Server) handleSRMTF(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, s.store.SRMTF())
}

// handleStratClear (admin): POST ?book=<name>[&scope=closed] resets a strategy's
// simulated trades (memory + DB). scope=closed keeps open positions and drops only
// the closed history; otherwise everything is wiped.
func (s *Server) handleStratClear(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "POST only", http.StatusMethodNotAllowed)
		return
	}
	closedOnly := r.URL.Query().Get("scope") == "closed"
	if !s.store.ClearStrategy(r.URL.Query().Get("book"), closedOnly) {
		http.Error(w, "unknown book", http.StatusBadRequest)
		return
	}
	writeJSON(w, map[string]any{"ok": true})
}

// handleEMAClose force-closes an open 銀河 (EMA-only) trade at market, recorded as
// 逾時 (expired). Admin only. POST {id}.
func (s *Server) handleEMAClose(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "POST only", http.StatusMethodNotAllowed)
		return
	}
	var in struct{ ID string }
	if json.NewDecoder(r.Body).Decode(&in) != nil || in.ID == "" {
		http.Error(w, "bad body", http.StatusBadRequest)
		return
	}
	if !s.store.ManualCloseEMA(in.ID) {
		http.Error(w, "找不到此進行中的部位(可能已平倉)", http.StatusNotFound)
		return
	}
	writeJSON(w, map[string]any{"ok": true})
}

// handleManualExit (admin): POST {book, id} force-closes an open trade at market,
// recorded as 動能衰弱. Covers every strategy except 銀河 (which uses ema-close).
func (s *Server) handleManualExit(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "POST only", http.StatusMethodNotAllowed)
		return
	}
	var in struct{ Book, ID string }
	if json.NewDecoder(r.Body).Decode(&in) != nil || in.Book == "" || in.ID == "" {
		http.Error(w, "bad body", http.StatusBadRequest)
		return
	}
	if !s.store.ManualExit(in.Book, in.ID) {
		http.Error(w, "找不到此進行中的部位(可能已平倉)", http.StatusNotFound)
		return
	}
	writeJSON(w, map[string]any{"ok": true})
}

// handleStratStates (admin): the on/off state of every strategy.
func (s *Server) handleStratStates(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, s.store.StrategyStates())
}

// handleStratToggle (admin): POST {name, on} enables/disables a strategy's entries.
func (s *Server) handleStratToggle(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "POST only", http.StatusMethodNotAllowed)
		return
	}
	var in struct {
		Name string
		On   bool
	}
	if json.NewDecoder(r.Body).Decode(&in) != nil || in.Name == "" {
		http.Error(w, "bad body", http.StatusBadRequest)
		return
	}
	s.store.SetStrategyEnabled(in.Name, in.On)
	writeJSON(w, map[string]any{"ok": true})
}

// handleStratConfig saves one strategy's admin tuning (類型 / 風控警語 / 最大止損% /
// 保本 / 分批止盈). Takes effect on the NEXT entry — open trades keep their levels.
func (s *Server) handleStratConfig(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "POST only", http.StatusMethodNotAllowed)
		return
	}
	var in struct {
		Name  string         `json:"name"`
		Cfg   cache.StratCfg `json:"cfg"`
		Reset bool           `json:"reset"` // true: 丟掉覆寫,回到程式預設
	}
	if json.NewDecoder(r.Body).Decode(&in) != nil || in.Name == "" {
		http.Error(w, "bad body", http.StatusBadRequest)
		return
	}
	if in.Reset {
		if !s.store.ResetStrategyConfig(in.Name) {
			http.Error(w, "unknown strategy", http.StatusBadRequest)
			return
		}
		writeJSON(w, map[string]any{"ok": true})
		return
	}
	if !s.store.SetStrategyConfig(in.Name, in.Cfg) {
		http.Error(w, "unknown strategy", http.StatusBadRequest)
		return
	}
	writeJSON(w, map[string]any{"ok": true})
}

// handleStratMeta serves the PUBLIC per-strategy meta (類型 tags + 風控警語 flag)
// that the strategy pages render. Admin-only fields are not exposed here.
func (s *Server) handleStratMeta(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, s.store.StrategyMeta())
}

// handleStrategyToday serves the home「今日策略 · 表現前三名」board: today's closed-trade
// performance across ALL strategies, best total-PnL first, top 3 — shown to everyone
// (incl. logged-out) as a teaser. Each row carries its tier; entering the strategy page
// itself is still gated by gateTab. Read-only aggregate over paper_trades.
func (s *Server) handleStrategyToday(w http.ResponseWriter, r *http.Request) {
	rows := s.store.StrategyToday() // 前三名績效公開(不分角色);進策略頁才由 gateTab 擋
	if len(rows) > 3 {
		rows = rows[:3]
	}
	writeJSON(w, map[string]any{"rows": rows})
}

// handleStratTeaser serves the免費牆 preview for a VIP strategy book: open positions'
// coin/direction/entry only. Member-gated (public gets 403 → login), so an insufficient
// member sees which trades exist without the full VIP detail.
func (s *Server) handleStratTeaser(w http.ResponseWriter, r *http.Request) {
	book := r.URL.Query().Get("book")
	switch book {
	case "paper", "gamble", "emaonly", "conv":
		writeJSON(w, s.store.StratTeaser(book))
	default:
		http.Error(w, "unknown book", http.StatusBadRequest)
	}
}

// handleTabPerms serves the PUBLIC tab→minimum-role map so the nav can hide what
// the caller can't reach. Exposing the requirement is harmless; the data itself
// is still gated server-side by gateTab.
func (s *Server) handleTabPerms(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, s.store.VisibleTabs())
}

// handleTabKinds serves the PUBLIC tab→type (資訊/訊號) map so the nav can split
// each tier into two rows.
func (s *Server) handleTabKinds(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, s.store.VisibleTabKinds())
}

// handleAdminTabPerms lists (GET) or updates (POST) the tab table. A POST carries
// a tab plus either a new role (身分) or a new kind (資訊/訊號) — whichever is set.
func (s *Server) handleAdminTabPerms(w http.ResponseWriter, r *http.Request) {
	if r.Method == http.MethodPost {
		var in struct {
			Tab  string `json:"tab"`
			Role string `json:"role"`
			Kind string `json:"kind"`
		}
		if json.NewDecoder(r.Body).Decode(&in) != nil || in.Tab == "" {
			http.Error(w, "bad body", http.StatusBadRequest)
			return
		}
		if in.Kind != "" {
			if !s.store.SetTabKind(in.Tab, in.Kind) {
				http.Error(w, "unknown tab, bad kind, or locked", http.StatusBadRequest)
				return
			}
		} else if !s.store.SetTabRole(in.Tab, in.Role) {
			http.Error(w, "unknown tab, bad role, or locked", http.StatusBadRequest)
			return
		}
		writeJSON(w, map[string]any{"ok": true})
		return
	}
	writeJSON(w, s.store.TabPerms())
}

// handleScoreLog serves the log of when coins crossed the ±20 signal line.
func (s *Server) handleScoreLog(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, s.store.ScoreLog())
}

// handleRisk serves the US/macro risk-backdrop strip.
func (s *Server) handleRisk(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, s.store.Risk())
}

func (s *Server) handleLiquidations(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, s.store.Liquidations())
}

func (s *Server) handleLiqHeat(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	writeJSON(w, s.store.LiquidationHeat(q.Get("coin"), q.Get("window")))
}

func (s *Server) handleETF(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, s.store.ETFData())
}

func (s *Server) handleStablecoins(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, s.store.StablecoinData())
}

// handleBTCSR serves BTC's support/resistance only — the public 戰場 draws its
// fortress walls from it. The full multi-coin monitor stays VIP (handleSR).
func (s *Server) handleBTCSR(w http.ResponseWriter, r *http.Request) { writeJSON(w, s.store.BTCSR()) }

// handleEMA200 serves the VIP EMA200 穿越 monitor (4H, 爆量脈搏面板的幣).
func (s *Server) handleEMA200(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, s.store.EMA200())
}

// handleEMA200History serves one page of the EMA200 穿越紀錄 (time window + page, like 訊號紀錄).
func (s *Server) handleEMA200History(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	writeJSON(w, s.store.EMA200History(atoi64(q.Get("win")), atoi(q.Get("page")), atoi(q.Get("size"))))
}

// handleNewsAlpha serves the 消息雷達 overview (source health, Korean premium, Polymarket movers).
// handlePatterns serves 型態掃描:?key=<型態> 回那個型態的列表(相似度降冪)+ 16 種型態的分數摘要。
func (s *Server) handlePatterns(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, s.store.Patterns(r.URL.Query().Get("key"), r.URL.Query().Get("tf")))
}

// handleWalls serves 掛單牆:range(±%)、mult(中位數幾倍)、min_usd、min_age(秒)、top、n(前幾名)、sort(size/near)、coin。
func (s *Server) handleWalls(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	writeJSON(w, s.store.Walls(cache.WallQuery{
		Range: atof(q.Get("range")), Mult: atof(q.Get("mult")), MinUSD: atof(q.Get("min_usd")),
		MinAge: atoi(q.Get("min_age")), Top: atoi(q.Get("top")), N: atoi(q.Get("n")),
		Sort: q.Get("sort"), Coin: q.Get("coin"),
	}))
}

func (s *Server) handleWallCoins(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, s.store.WallCoins())
}

// handleWallCards serves 掛單牆圖表:coins(逗號分隔,最多 6)、range、mult、min_usd、min_age、win(1h/2h/4h)。
func (s *Server) handleWallCards(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	win := map[string]time.Duration{"30m": 30 * time.Minute, "1h": time.Hour, "2h": 2 * time.Hour, "4h": 4 * time.Hour}[q.Get("win")]
	writeJSON(w, s.store.WallCards(strings.Split(q.Get("coins"), ","), cache.WallQuery{
		Range: atof(q.Get("range")), Mult: atof(q.Get("mult")), MinUSD: atof(q.Get("min_usd")), MinAge: atoi(q.Get("min_age")),
	}, win))
}

// handleWallHistory serves 掛單牆回看:coin(空 = 全部)、window(1h/4h/24h)、mult、min_usd、min_age。
func (s *Server) handleWallHistory(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	win := map[string]time.Duration{"1h": time.Hour, "4h": 4 * time.Hour, "24h": 24 * time.Hour}[q.Get("window")]
	writeJSON(w, s.store.WallHistory(q.Get("coin"), win, atof(q.Get("mult")), atof(q.Get("min_usd")), atoi(q.Get("min_age"))))
}

func (s *Server) handleNewsAlpha(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, s.store.NewsAlpha())
}

// handleNewsAlphaEvents serves one page of tagged news events (filters: source / category / coin).
func (s *Server) handleNewsAlphaEvents(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	writeJSON(w, s.store.NewsAlphaEvents(atoi64(q.Get("win")), atoi(q.Get("page")), atoi(q.Get("size")),
		q.Get("source"), q.Get("category"), q.Get("coin")))
}

// handleNewsAlphaStats serves the price-reaction statistics by category / source.
func (s *Server) handleNewsAlphaStats(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, s.store.NewsAlphaStats(atoi64(r.URL.Query().Get("win"))))
}

// handleNewsAlphaDelete (admin): POST {id} removes one news event (memory + DB).
func (s *Server) handleNewsAlphaDelete(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "POST only", http.StatusMethodNotAllowed)
		return
	}
	var in struct{ ID string }
	if json.NewDecoder(r.Body).Decode(&in) != nil || in.ID == "" {
		http.Error(w, "bad body", http.StatusBadRequest)
		return
	}
	if !s.store.NewsAlphaDelete(in.ID) {
		http.Error(w, "找不到這則紀錄(可能已刪除)", http.StatusNotFound)
		return
	}
	writeJSON(w, map[string]any{"ok": true})
}

// handleNewsAlphaClear (admin): POST wipes every news event (the paper book is cleared separately).
func (s *Server) handleNewsAlphaClear(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "POST only", http.StatusMethodNotAllowed)
		return
	}
	writeJSON(w, map[string]any{"ok": true, "deleted": s.store.NewsAlphaClear()})
}

// handleNewsAlphaBook serves the 消息雷達 paper book (observe-only).
func (s *Server) handleNewsAlphaBook(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, s.store.NewsAlphaBookState())
}

// handleSR serves the VIP 支撐壓力 monitor: mainstream coins' current support &
// resistance levels and breach status (no trades).
func (s *Server) handleSR(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, s.store.SR())
}

// handleUpbit serves the recent Upbit announcements (Korean titles translated to
// Traditional Chinese), newest first.
func (s *Server) handleUpbit(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, s.store.UpbitBoard())
}

// handleNews serves the GDELT market-moving headlines (translated to Traditional
// Chinese), newest first.
func (s *Server) handleNews(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, s.store.News())
}

// handleFunding serves the OKX funding-rate board.
func (s *Server) handleFunding(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, s.store.FundingBoard())
}

// handleUnlock serves the DefiLlama token-unlock board.
func (s *Server) handleUnlock(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, s.store.Unlocks())
}

// handleRobinhood serves the Robinhood 上架 board.
func (s *Server) handleRobinhood(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, s.store.RobinhoodBoard())
}

// handleMarketAI serves the hourly 大盤 AI 分析.
func (s *Server) handleMarketAI(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, s.store.MarketAI())
}

// handleSectors serves the hourly 板塊強弱/輪動 board.
func (s *Server) handleSectors(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, s.store.SectorBoard())
}

// handleEvents serves the full high-impact US economic calendar.
func (s *Server) handleEvents(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, s.store.Events())
}

// handleKlines serves recent OHLC candles for the detail-drawer chart.
func (s *Server) handleKlines(w http.ResponseWriter, r *http.Request) {
	coin := strings.ToUpper(strings.TrimSpace(r.URL.Query().Get("coin")))
	if coin == "" {
		http.Error(w, "coin required", http.StatusBadRequest)
		return
	}
	interval := r.URL.Query().Get("interval")
	switch interval {
	case "15m", "1h", "2h", "4h", "1d": // 幣種明細 K 線圖可選 15m / 1H / 2H / 4H
	default:
		interval = "1h"
	}
	kl, err := s.store.Klines(coin, interval, 260) // extra bars so EMA200 is valid
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadGateway)
		return
	}
	writeJSON(w, kl)
}

// handleCoinDetail serves the full per-coin score card at /api/coin/{COIN}.
// Data is fetched fresh on each request for the requested coin.
func (s *Server) handleCoinDetail(w http.ResponseWriter, r *http.Request) {
	coin := strings.ToUpper(strings.Trim(strings.TrimPrefix(r.URL.Path, "/api/coin/"), "/"))
	if coin == "" {
		http.Error(w, "coin required", http.StatusBadRequest)
		return
	}
	detail, err := s.store.Detail(coin)
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadGateway)
		return
	}
	// 免費牆:未達會員只回 teaser —— 幣種 + 多空方向 + 綜合評分(方向/評分在公開排行本就有)。
	// 付費內容(評分理由 rationale、評分依據 breakdown、相關幣種 related、細部 stats)
	// 一律不放進回應,避免任何外流;會員以上照回完整 detail。
	if !auth.AtLeast(s.roleOf(r), auth.RoleMember) {
		writeJSON(w, map[string]any{
			"coin":       detail.Coin,
			"bias":       detail.Bias,
			"bias_label": detail.BiasLabel,
			"rating":     detail.Rating,
			"sector":     detail.Sector,
			"locked":     true,
		})
		return
	}
	writeJSON(w, detail)
}

func writeJSON(w http.ResponseWriter, v any) {
	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(v)
}

func cors(h http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Access-Control-Allow-Origin", "*")
		w.Header().Set("Access-Control-Allow-Methods", "GET, POST, PUT, DELETE, OPTIONS")
		w.Header().Set("Access-Control-Allow-Headers", "Authorization, Content-Type")
		if r.Method == http.MethodOptions {
			w.WriteHeader(http.StatusNoContent)
			return
		}
		h.ServeHTTP(w, r)
	})
}

// noDirListing 404s directory requests so FileServer can't render an index of
// /uploads/* (member asset proofs must not be enumerable).
func noDirListing(h http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "" || strings.HasSuffix(r.URL.Path, "/") {
			http.NotFound(w, r)
			return
		}
		h.ServeHTTP(w, r)
	})
}

func abs(i int) int {
	if i < 0 {
		return -i
	}
	return i
}
