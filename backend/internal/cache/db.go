package cache

import (
	"database/sql"
	"strings"
	"time"

	_ "github.com/go-sql-driver/mysql"
)

// db.go persists the two things we want to verify across restarts: the score
// cross log (±20 signals) and the paper-trade books, plus users / site config /
// articles / push subs for the member platform. Backed by MySQL (same server).

// Schema is the MySQL DDL. Each statement is executed separately (the driver
// does not run multi-statement Exec unless multiStatements=true). VARCHAR(191)
// is used for indexed/PK string columns so they fit the utf8mb4 index limit.
const Schema = `
CREATE TABLE IF NOT EXISTS news_events (
  id          VARCHAR(191) NOT NULL PRIMARY KEY,
  ts          BIGINT NOT NULL,
  pub         BIGINT NOT NULL DEFAULT 0,
  source      VARCHAR(64) NOT NULL,
  category    VARCHAR(32) NOT NULL,
  coin        VARCHAR(32) NOT NULL DEFAULT '',
  coins       VARCHAR(255) NOT NULL DEFAULT '',
  title       TEXT,
  title_zh    TEXT,
  url         VARCHAR(1024),
  dir         VARCHAR(8) NOT NULL DEFAULT '',
  strength    TINYINT NOT NULL DEFAULT 0,
  tradable    TINYINT NOT NULL DEFAULT 0,
  value       DOUBLE NOT NULL DEFAULT 0,
  ai_dir      VARCHAR(8) NOT NULL DEFAULT '',
  ai_strength TINYINT NOT NULL DEFAULT 0,
  ai_reason   VARCHAR(255) NOT NULL DEFAULT '',
  price0      DOUBLE NOT NULL DEFAULT 0,
  r1m         DOUBLE NULL,
  r5m         DOUBLE NULL,
  r15m        DOUBLE NULL,
  r1h         DOUBLE NULL,
  r4h         DOUBLE NULL,
  up60        DOUBLE NULL,
  dn60        DOUBLE NULL,
  filled      TINYINT NOT NULL DEFAULT 0,
  traded      TINYINT NOT NULL DEFAULT 0,
  late        TINYINT NOT NULL DEFAULT 0,
  stage       TINYINT NOT NULL DEFAULT 0,
  nopx        TINYINT NOT NULL DEFAULT 0,
  KEY idx_ne_ts (ts),
  KEY idx_ne_fill (stage, ts),
  KEY idx_ne_cat (category, ts)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4;

CREATE TABLE IF NOT EXISTS ema200_events (
  ts    BIGINT NOT NULL,
  coin  VARCHAR(32) NOT NULL,
  dir   VARCHAR(8),
  close DOUBLE,
  ema   DOUBLE,
  KEY idx_e2_ts (ts)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4;

CREATE TABLE IF NOT EXISTS score_events (
  ts    BIGINT NOT NULL,
  coin  VARCHAR(32) NOT NULL,
  score INT,
  bias  VARCHAR(16),
  price DOUBLE,
  KEY idx_se_ts (ts)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4;

CREATE TABLE IF NOT EXISTS paper_trades (
  id         VARCHAR(191) PRIMARY KEY,
  book       VARCHAR(32) NOT NULL,
  coin       VARCHAR(32), dir VARCHAR(8), score INT,
  entry      DOUBLE, tp DOUBLE, sl DOUBLE, cur DOUBLE, pnl_pct DOUBLE,
  status     VARCHAR(16), outcome VARCHAR(16),
  open_time  BIGINT, close_time BIGINT,
  oi DOUBLE DEFAULT 0, cvd DOUBLE DEFAULT 0, funding DOUBLE DEFAULT 0,
  tp1 DOUBLE NOT NULL DEFAULT 0, tp2 DOUBLE NOT NULL DEFAULT 0, tp3 DOUBLE NOT NULL DEFAULT 0,
  legs TINYINT NOT NULL DEFAULT 0, filled DOUBLE NOT NULL DEFAULT 0, realized DOUBLE NOT NULL DEFAULT 0,
  be_hit TINYINT NOT NULL DEFAULT 0, be_price DOUBLE NOT NULL DEFAULT 0,
  max_gain DOUBLE NOT NULL DEFAULT 0,
  oi_1h DOUBLE NOT NULL DEFAULT 0, cvd_1h DOUBLE NOT NULL DEFAULT 0, long_acct DOUBLE NOT NULL DEFAULT 0,
  chg_24 DOUBLE NOT NULL DEFAULT 0, surge_x DOUBLE NOT NULL DEFAULT 0, btc_1h DOUBLE NOT NULL DEFAULT 0,
  vol_24 DOUBLE NOT NULL DEFAULT 0,
  wick_pct DOUBLE NOT NULL DEFAULT 0, ema_dist DOUBLE NOT NULL DEFAULT 0, bar_atr DOUBLE NOT NULL DEFAULT 0,
  spike_x DOUBLE NOT NULL DEFAULT 0, btc_15m DOUBLE NOT NULL DEFAULT 0,
  KEY idx_pt_open (open_time)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4;

CREATE TABLE IF NOT EXISTS liquidations (
  ts BIGINT NOT NULL, coin VARCHAR(32) NOT NULL, side VARCHAR(8), px DOUBLE, usd DOUBLE,
  KEY idx_liq_ts (ts)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4;

CREATE TABLE IF NOT EXISTS users (
  username  VARCHAR(191) PRIMARY KEY,
  pass_hash VARCHAR(255) NOT NULL,
  role      VARCHAR(16) NOT NULL DEFAULT 'member',
  status    VARCHAR(16) NOT NULL DEFAULT 'active',
  uid       VARCHAR(64)  NOT NULL DEFAULT '',
  created   BIGINT,
  expiry    BIGINT DEFAULT 0,
  notes     VARCHAR(255) NOT NULL DEFAULT '',
  proof     VARCHAR(512) NOT NULL DEFAULT '',
  -- 推薦系統. ref_code is NULLable on purpose: MySQL's UNIQUE index permits many
  -- NULLs but only ONE '' — a NOT NULL DEFAULT '' column could never take a second
  -- user before backfill. ref_by is set ONCE at registration and never changes.
  ref_code  VARCHAR(16) NULL,
  ref_by    VARCHAR(191) NOT NULL DEFAULT '',
  ref_ok    TINYINT NOT NULL DEFAULT 0,
  UNIQUE KEY uk_ref_code (ref_code),
  KEY idx_ref_by (ref_by)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4;

-- 推薦獎勵申請. UNIQUE(username,tier) makes "每檔只能領一次" a DB-level guarantee,
-- so a double-click or two concurrent requests can never book the same tier twice.
CREATE TABLE IF NOT EXISTS referral_rewards (
  id        BIGINT AUTO_INCREMENT PRIMARY KEY,
  username  VARCHAR(191) NOT NULL,
  tier      INT NOT NULL,           -- 第幾次兌換(每 10 個合格解鎖一次額度)
  qualified INT NOT NULL,           -- 申請當下的合格人數(留證)
  kind      VARCHAR(16) NOT NULL DEFAULT 'usdt', -- usdt(30U) | merch(BITUNIX 周邊)
  -- 「周邊每人限一組」的 DB 級保證:merch 列填 username,usdt 列填 NULL。
  -- MySQL 的 UNIQUE 允許多個 NULL,所以 usdt 不受限,merch 每人只塞得下一列。
  merch_key VARCHAR(191) NULL,
  status    VARCHAR(16) NOT NULL DEFAULT 'pending', -- pending | approved
  applied   BIGINT,
  reviewed  BIGINT,
  UNIQUE KEY uk_user_tier (username, tier),
  UNIQUE KEY uk_merch_once (merch_key),
  KEY idx_rr_user_applied (username, applied),
  KEY idx_rr_status (status)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4;

CREATE TABLE IF NOT EXISTS site_config (
  k VARCHAR(191) PRIMARY KEY,
  v LONGTEXT
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4;

CREATE TABLE IF NOT EXISTS articles (
  id      BIGINT AUTO_INCREMENT PRIMARY KEY,
  title   VARCHAR(512) NOT NULL DEFAULT '',
  cover   VARCHAR(512) NOT NULL DEFAULT '',
  tags    VARCHAR(512) NOT NULL DEFAULT '',
  blocks  LONGTEXT,
  created BIGINT,
  updated BIGINT,
  pinned  TINYINT NOT NULL DEFAULT 0
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4;

CREATE TABLE IF NOT EXISTS push_subs (
  id       VARCHAR(64) PRIMARY KEY,   -- sha256(endpoint) hex, endpoints exceed the 191 index limit
  endpoint TEXT NOT NULL,
  username VARCHAR(191),
  sub      LONGTEXT
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4;

-- 每個使用者的推播類型明確選擇({topic:bool})。沒選過的 topic 用其預設值(目前全部預設
-- 開啟),所以現有使用者不受影響、日後新增的類型也有合理預設。
CREATE TABLE IF NOT EXISTS push_prefs (
  username   VARCHAR(191) PRIMARY KEY,
  prefs_json LONGTEXT   -- {topic:bool} 明確選擇;沒選的 topic 用其預設值
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4;

-- 錘子/流星 插針命中紀錄:持久化,重啟不清除。UNIQUE(coin,tf,ts) 讓同一根棒的
-- 命中不會重複寫入(重啟後首 tick 只建基準,本就不會重測,這是雙保險)。
CREATE TABLE IF NOT EXISTS pin_hits (
  id      BIGINT AUTO_INCREMENT PRIMARY KEY,
  coin    VARCHAR(32) NOT NULL,
  tf      VARCHAR(4)  NOT NULL,   -- 1H | 4H
  kind    VARCHAR(16) NOT NULL,   -- hammer | star
  price   DOUBLE,
  ts      BIGINT NOT NULL,        -- 命中棒的開盤時戳(ms)
  created BIGINT,
  UNIQUE KEY uk_pin (coin, tf, ts),
  KEY idx_pin_ts (ts)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4;

-- 會員申請升級 VIP:上傳入金證明 + 交易量證明,後台審核通過即升級為 vip。
-- UNIQUE(username) → 每人一列;駁回後可重新申請(upsert 覆蓋回 pending)。
CREATE TABLE IF NOT EXISTS vip_applications (
  id            BIGINT AUTO_INCREMENT PRIMARY KEY,
  username      VARCHAR(191) NOT NULL,
  deposit_proof VARCHAR(512) NOT NULL DEFAULT '',  -- 入金證明圖 URL
  volume_proof  VARCHAR(512) NOT NULL DEFAULT '',  -- 交易量證明圖 URL
  status        VARCHAR(16)  NOT NULL DEFAULT 'pending', -- pending | approved | rejected
  applied       BIGINT,
  reviewed      BIGINT,
  UNIQUE KEY uk_vip_user (username),
  KEY idx_vip_status (status)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4;
CREATE TABLE IF NOT EXISTS bitunix_follows (
  trade_id   VARCHAR(191) NOT NULL,        -- 紙上策略單 ID
  acct       VARCHAR(32)  NOT NULL,        -- 帳號 label(帳1/帳2…)
  symbol     VARCHAR(32)  NOT NULL,        -- 交易所合約
  pos_id     VARCHAR(64)  NOT NULL DEFAULT '',
  dir        VARCHAR(8)   NOT NULL,        -- long | short
  factor     DOUBLE       NOT NULL DEFAULT 1,
  orig_qty   DOUBLE       NOT NULL DEFAULT 0,
  base_prec  INT          NOT NULL DEFAULT 0,
  quote_prec INT          NOT NULL DEFAULT 0,
  hedge      TINYINT      NOT NULL DEFAULT 0,
  filled     DOUBLE       NOT NULL DEFAULT 0,
  PRIMARY KEY (trade_id, acct)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4;
`

// DB wraps the SQL handle for persistence.
type DB struct{ sql *sql.DB }

// OpenMySQL opens a MySQL connection, verifies it, and ensures the schema. It
// returns the raw *sql.DB so the migration tool can reuse it. dsn is the
// go-sql-driver DSN, e.g. "user:pass@tcp(127.0.0.1:3306)/datahunter?charset=utf8mb4".
func OpenMySQL(dsn string) (*sql.DB, error) {
	d, err := sql.Open("mysql", dsn)
	if err != nil {
		return nil, err
	}
	d.SetConnMaxLifetime(3 * time.Minute)
	d.SetMaxOpenConns(10)
	d.SetMaxIdleConns(5)
	if err := d.Ping(); err != nil {
		d.Close()
		return nil, err
	}
	// legacy push_subs used the (often >191-char) endpoint as PRIMARY KEY, which
	// made every subscription INSERT fail on MySQL. Rebuild it with a hashed id
	// PK. Safe to drop: subscriptions are transient and clients auto re-register.
	var tbl, hasID int
	d.QueryRow(`SELECT COUNT(*) FROM information_schema.TABLES WHERE TABLE_SCHEMA=DATABASE() AND TABLE_NAME='push_subs'`).Scan(&tbl)
	d.QueryRow(`SELECT COUNT(*) FROM information_schema.COLUMNS WHERE TABLE_SCHEMA=DATABASE() AND TABLE_NAME='push_subs' AND COLUMN_NAME='id'`).Scan(&hasID)
	if tbl > 0 && hasID == 0 {
		d.Exec("DROP TABLE push_subs")
	}
	// strip "-- ..." line comments before splitting on ';' so a ';' inside a
	// comment can never cut a statement in half.
	lines := strings.Split(Schema, "\n")
	for i, ln := range lines {
		if idx := strings.Index(ln, "--"); idx >= 0 {
			lines[i] = ln[:idx]
		}
	}
	for _, stmt := range strings.Split(strings.Join(lines, "\n"), ";") {
		if strings.TrimSpace(stmt) == "" {
			continue
		}
		if _, err := d.Exec(stmt); err != nil {
			d.Close()
			return nil, err
		}
	}
	// add the articles.pinned column to pre-existing tables (CREATE ... IF NOT
	// EXISTS won't alter an already-created table). Idempotent: skip if present.
	var hasPinned int
	d.QueryRow(`SELECT COUNT(*) FROM information_schema.COLUMNS WHERE TABLE_SCHEMA=DATABASE() AND TABLE_NAME='articles' AND COLUMN_NAME='pinned'`).Scan(&hasPinned)
	if hasPinned == 0 {
		d.Exec(`ALTER TABLE articles ADD COLUMN pinned TINYINT NOT NULL DEFAULT 0`)
	}
	// multi-TP (分批止盈) state columns on pre-existing paper_trades tables. Idempotent.
	for col, ddl := range map[string]string{
		"tp1":      "ADD COLUMN tp1 DOUBLE NOT NULL DEFAULT 0",
		"tp2":      "ADD COLUMN tp2 DOUBLE NOT NULL DEFAULT 0",
		"tp3":      "ADD COLUMN tp3 DOUBLE NOT NULL DEFAULT 0",
		"legs":     "ADD COLUMN legs TINYINT NOT NULL DEFAULT 0",
		"filled":   "ADD COLUMN filled DOUBLE NOT NULL DEFAULT 0",
		"realized": "ADD COLUMN realized DOUBLE NOT NULL DEFAULT 0",
		"be_hit":   "ADD COLUMN be_hit TINYINT NOT NULL DEFAULT 0",
		"be_price": "ADD COLUMN be_price DOUBLE NOT NULL DEFAULT 0",
		"max_gain": "ADD COLUMN max_gain DOUBLE NOT NULL DEFAULT 0",
		// 進場因子快照(entrytags.go)
		"oi_1h":     "ADD COLUMN oi_1h DOUBLE NOT NULL DEFAULT 0",
		"cvd_1h":    "ADD COLUMN cvd_1h DOUBLE NOT NULL DEFAULT 0",
		"long_acct": "ADD COLUMN long_acct DOUBLE NOT NULL DEFAULT 0",
		"chg_24":    "ADD COLUMN chg_24 DOUBLE NOT NULL DEFAULT 0",
		"surge_x":   "ADD COLUMN surge_x DOUBLE NOT NULL DEFAULT 0",
		"btc_1h":    "ADD COLUMN btc_1h DOUBLE NOT NULL DEFAULT 0",
		"vol_24":    "ADD COLUMN vol_24 DOUBLE NOT NULL DEFAULT 0",
		"wick_pct":  "ADD COLUMN wick_pct DOUBLE NOT NULL DEFAULT 0",
		"ema_dist":  "ADD COLUMN ema_dist DOUBLE NOT NULL DEFAULT 0",
		"bar_atr":   "ADD COLUMN bar_atr DOUBLE NOT NULL DEFAULT 0",
		"spike_x":   "ADD COLUMN spike_x DOUBLE NOT NULL DEFAULT 0",
		"btc_15m":   "ADD COLUMN btc_15m DOUBLE NOT NULL DEFAULT 0",
		// 進場後 1H/2H/4H/8H/16H/24H 價格漲跌%(afterprice.go);NULL = 還沒補
		"after_1h":  "ADD COLUMN after_1h DOUBLE NULL",
		"after_2h":  "ADD COLUMN after_2h DOUBLE NULL",
		"after_4h":  "ADD COLUMN after_4h DOUBLE NULL",
		"after_8h":  "ADD COLUMN after_8h DOUBLE NULL",
		"after_16h": "ADD COLUMN after_16h DOUBLE NULL",
		"after_24h": "ADD COLUMN after_24h DOUBLE NULL",
		// EMA200 / 大盤環境(regime.go)
		"ema200_dist": "ADD COLUMN ema200_dist DOUBLE NOT NULL DEFAULT 0",
		"btc_ema200":  "ADD COLUMN btc_ema200 DOUBLE NOT NULL DEFAULT 0",
		"breadth":     "ADD COLUMN breadth DOUBLE NOT NULL DEFAULT 0",
		// 啟動時舊單補欄位(histtag.go)處理過 = 1,下次啟動不再重抓
		"hist_tagged": "ADD COLUMN hist_tagged TINYINT NOT NULL DEFAULT 0",
		// 最大回撤%(波動突破):進場後最不利的位置,≤ 0
		"max_dd": "ADD COLUMN max_dd DOUBLE NOT NULL DEFAULT 0",
		// 最大獲利出現的時間(唐奇安)
		"peak_ms": "ADD COLUMN peak_ms BIGINT NOT NULL DEFAULT 0",
		// 脈衝星進場因子:離 24h 高點 %、BTC 前 4h %
		"high24_dist": "ADD COLUMN high24_dist DOUBLE NOT NULL DEFAULT 0",
		"btc_4h":      "ADD COLUMN btc_4h DOUBLE NOT NULL DEFAULT 0",
		"btc_24h":     "ADD COLUMN btc_24h DOUBLE NOT NULL DEFAULT 0",
		"rsi14":       "ADD COLUMN rsi14 DOUBLE NOT NULL DEFAULT 0",
	} {
		var has int
		d.QueryRow(`SELECT COUNT(*) FROM information_schema.COLUMNS WHERE TABLE_SCHEMA=DATABASE() AND TABLE_NAME='paper_trades' AND COLUMN_NAME=?`, col).Scan(&has)
		if has == 0 {
			d.Exec(`ALTER TABLE paper_trades ` + ddl)
		}
	}
	// 消息雷達:停機補記旗標(late)。Idempotent.
	var hasLate int
	d.QueryRow(`SELECT COUNT(*) FROM information_schema.COLUMNS WHERE TABLE_SCHEMA=DATABASE() AND TABLE_NAME='news_events' AND COLUMN_NAME='late'`).Scan(&hasLate)
	if hasLate == 0 {
		d.Exec(`ALTER TABLE news_events ADD COLUMN late TINYINT NOT NULL DEFAULT 0`)
	}
	// 消息雷達:逐時間點回填(stage)與「幣安沒有這個幣」(nopx)。第一次加欄位時由舊的 filled 換算,
	// 並把「標成已回填、卻一個價格都沒有」的紀錄(舊版幣價表空著時誤判)重設成 0,讓它重新補。
	var hasStage int
	d.QueryRow(`SELECT COUNT(*) FROM information_schema.COLUMNS WHERE TABLE_SCHEMA=DATABASE() AND TABLE_NAME='news_events' AND COLUMN_NAME='stage'`).Scan(&hasStage)
	if hasStage == 0 {
		if _, err := d.Exec(`ALTER TABLE news_events ADD COLUMN stage TINYINT NOT NULL DEFAULT 0`); err == nil {
			d.Exec(`UPDATE news_events SET stage = CASE WHEN filled >= 2 THEN 5 WHEN filled = 1 THEN 4 ELSE 0 END`)
			d.Exec(`UPDATE news_events SET stage = 0, filled = 0 WHERE coin <> '' AND filled > 0 AND r1m IS NULL AND r5m IS NULL AND r15m IS NULL AND r1h IS NULL`)
		}
	}
	var hasNoPx int
	d.QueryRow(`SELECT COUNT(*) FROM information_schema.COLUMNS WHERE TABLE_SCHEMA=DATABASE() AND TABLE_NAME='news_events' AND COLUMN_NAME='nopx'`).Scan(&hasNoPx)
	if hasNoPx == 0 {
		d.Exec(`ALTER TABLE news_events ADD COLUMN nopx TINYINT NOT NULL DEFAULT 0`)
	}
	// 推薦系統 columns on pre-existing users tables. Idempotent.
	for col, ddl := range map[string]string{
		"ref_code": "ADD COLUMN ref_code VARCHAR(16) NULL",
		"ref_by":   "ADD COLUMN ref_by VARCHAR(191) NOT NULL DEFAULT ''",
		"ref_ok":   "ADD COLUMN ref_ok TINYINT NOT NULL DEFAULT 0",
	} {
		var has int
		d.QueryRow(`SELECT COUNT(*) FROM information_schema.COLUMNS WHERE TABLE_SCHEMA=DATABASE() AND TABLE_NAME='users' AND COLUMN_NAME=?`, col).Scan(&has)
		if has == 0 {
			d.Exec(`ALTER TABLE users ` + ddl)
		}
	}
	// 獎勵品項 columns on pre-existing referral_rewards tables. Idempotent.
	// 舊資料一律視為 usdt(那時候只有一種獎勵),merch_key 留 NULL 不佔用限額。
	for col, ddl := range map[string]string{
		"kind":      "ADD COLUMN kind VARCHAR(16) NOT NULL DEFAULT 'usdt'",
		"merch_key": "ADD COLUMN merch_key VARCHAR(191) NULL",
	} {
		var has int
		d.QueryRow(`SELECT COUNT(*) FROM information_schema.COLUMNS WHERE TABLE_SCHEMA=DATABASE() AND TABLE_NAME='referral_rewards' AND COLUMN_NAME=?`, col).Scan(&has)
		if has == 0 {
			d.Exec(`ALTER TABLE referral_rewards ` + ddl)
		}
	}
	for idx, ddl := range map[string]string{
		"uk_merch_once":      "ADD UNIQUE KEY uk_merch_once (merch_key)",
		"idx_rr_user_applied": "ADD KEY idx_rr_user_applied (username, applied)",
	} {
		var has int
		d.QueryRow(`SELECT COUNT(*) FROM information_schema.STATISTICS WHERE TABLE_SCHEMA=DATABASE() AND TABLE_NAME='referral_rewards' AND INDEX_NAME=?`, idx).Scan(&has)
		if has == 0 {
			d.Exec(`ALTER TABLE referral_rewards ` + ddl)
		}
	}
	// …and their indexes (ADD COLUMN doesn't bring the keys from the CREATE above).
	for idx, ddl := range map[string]string{
		"uk_ref_code": "ADD UNIQUE KEY uk_ref_code (ref_code)",
		"idx_ref_by":  "ADD KEY idx_ref_by (ref_by)",
	} {
		var has int
		d.QueryRow(`SELECT COUNT(*) FROM information_schema.STATISTICS WHERE TABLE_SCHEMA=DATABASE() AND TABLE_NAME='users' AND INDEX_NAME=?`, idx).Scan(&has)
		if has == 0 {
			d.Exec(`ALTER TABLE users ` + ddl)
		}
	}
	return d, nil
}

func openDB(dsn string) (*DB, error) {
	d, err := OpenMySQL(dsn)
	if err != nil {
		return nil, err
	}
	return &DB{d}, nil
}

// User is an account row for the public web build.
type User struct {
	Username string `json:"username"`
	Role     string `json:"role"`
	Status   string `json:"status"`
	UID      string `json:"uid"`
	Created  int64  `json:"created"`
	Expiry   int64  `json:"expiry"`
	Notes    string `json:"notes"`
	Proof    string `json:"proof"` // asset-proof image URL path
}

func (db *DB) upsertUser(username, passHash, role, status string) {
	db.sql.Exec(`INSERT INTO users(username,pass_hash,role,status,created) VALUES(?,?,?,?,?)
	  ON DUPLICATE KEY UPDATE role=VALUES(role), status=VALUES(status)`,
		username, passHash, role, status, time.Now().UnixMilli())
}

// setPassword updates ONLY the password hash for an existing user (case-sensitive
// match). upsertUser intentionally never touches pass_hash, so password changes go
// through here. Returns false if no such user (0 rows affected) or on error.
func (db *DB) setPassword(username, passHash string) bool {
	res, err := db.sql.Exec(`UPDATE users SET pass_hash=? WHERE username=? COLLATE utf8mb4_bin`, passHash, username)
	if err != nil {
		return false
	}
	n, _ := res.RowsAffected()
	return n > 0
}

// userAuth returns (passHash, role, status) for a username, ok=false if absent.
// COLLATE utf8mb4_bin forces a CASE-SENSITIVE match: "Hsuan" must not log into
// "hsuan" (MySQL's default ci collation would otherwise treat them as equal).
func (db *DB) userAuth(username string) (hash, role, status string, ok bool) {
	row := db.sql.QueryRow(`SELECT pass_hash,role,status FROM users WHERE username=? COLLATE utf8mb4_bin`, username)
	if err := row.Scan(&hash, &role, &status); err != nil {
		return "", "", "", false
	}
	return hash, role, status, true
}

// userRoleStatus returns the CURRENT role+status (no password), for live gating
// so bans / role changes take effect immediately, not at token expiry.
func (db *DB) userRoleStatus(username string) (role, status string, ok bool) {
	row := db.sql.QueryRow(`SELECT role,status FROM users WHERE username=? COLLATE utf8mb4_bin`, username)
	if err := row.Scan(&role, &status); err != nil {
		return "", "", false
	}
	return role, status, true
}

// userCreated returns the account's registration epoch (ms), or 0 if unknown.
func (db *DB) userCreated(username string) int64 {
	var created int64
	row := db.sql.QueryRow(`SELECT created FROM users WHERE username=? COLLATE utf8mb4_bin`, username)
	if err := row.Scan(&created); err != nil {
		return 0
	}
	return created
}

// registerUser inserts a self-registered account in "pending" review status.
func (db *DB) registerUser(username, passHash, uid, notes, proof, refBy string) {
	db.sql.Exec(`INSERT INTO users(username,pass_hash,role,status,uid,created,notes,proof,ref_by)
	  VALUES(?,?,?,?,?,?,?,?,?)`,
		username, passHash, "member", "pending", uid, time.Now().UnixMilli(), notes, proof, refBy)
	db.refCodeOf(username) // 立刻發自己的推薦碼(refCodeOf 生成並寫入)
}

func (db *DB) listUsers() []User {
	rows, err := db.sql.Query(`SELECT username,role,status,uid,created,expiry,notes,proof FROM users ORDER BY created DESC`)
	if err != nil {
		return nil
	}
	defer rows.Close()
	var out []User
	for rows.Next() {
		var u User
		if rows.Scan(&u.Username, &u.Role, &u.Status, &u.UID, &u.Created, &u.Expiry, &u.Notes, &u.Proof) == nil {
			out = append(out, u)
		}
	}
	return out
}

func (db *DB) setUserRole(username, role, status string) {
	db.sql.Exec(`UPDATE users SET role=?, status=? WHERE username=?`, role, status, username)
}

func (db *DB) deleteUser(username string) {
	db.sql.Exec(`DELETE FROM users WHERE username=?`, username)
	db.sql.Exec(`DELETE FROM push_subs WHERE username=?`, username)  // clean their push subs too
	db.sql.Exec(`DELETE FROM push_prefs WHERE username=?`, username) // and their push preferences
}

func (db *DB) userExists(username string) bool {
	var n int
	db.sql.QueryRow(`SELECT count(*) FROM users WHERE username=?`, username).Scan(&n)
	return n > 0
}

func (db *DB) insertScoreEvent(e ScoreEvent) {
	db.sql.Exec(`INSERT INTO score_events(ts,coin,score,bias,price) VALUES(?,?,?,?,?)`,
		e.Time.UnixMilli(), e.Coin, e.Score, e.Bias, e.Price)
}

// loadScoreEvents returns the most recent events, oldest-first (matching the
// in-memory scoreLog convention; ScoreLog() reverses to newest-first).
func (db *DB) loadScoreEvents(limit int) []ScoreEvent {
	rows, err := db.sql.Query(`SELECT ts,coin,score,bias,price FROM score_events ORDER BY ts DESC LIMIT ?`, limit)
	if err != nil {
		return nil
	}
	defer rows.Close()
	var out []ScoreEvent
	for rows.Next() {
		var ts int64
		var e ScoreEvent
		if err := rows.Scan(&ts, &e.Coin, &e.Score, &e.Bias, &e.Price); err != nil {
			continue
		}
		e.Time = time.UnixMilli(ts).UTC()
		out = append(out, e)
	}
	for i, j := 0, len(out)-1; i < j; i, j = i+1, j-1 {
		out[i], out[j] = out[j], out[i]
	}
	return out
}

func (db *DB) upsertTrade(book string, t *PaperTrade) {
	var ct int64
	if t.CloseTime != nil {
		ct = t.CloseTime.UnixMilli()
	}
	db.sql.Exec(`INSERT INTO paper_trades
	  (id,book,coin,dir,score,entry,tp,sl,cur,pnl_pct,status,outcome,open_time,close_time,oi,cvd,funding,tp1,tp2,tp3,legs,filled,realized,be_hit,be_price,max_gain,
	   oi_1h,cvd_1h,long_acct,chg_24,surge_x,btc_1h,vol_24,wick_pct,ema_dist,bar_atr,spike_x,btc_15m,
	   ema200_dist,btc_ema200,breadth,max_dd,peak_ms,high24_dist,btc_4h,btc_24h,rsi14)
	  VALUES(?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?)
	  ON DUPLICATE KEY UPDATE
	    cur=VALUES(cur), pnl_pct=VALUES(pnl_pct), status=VALUES(status),
	    outcome=VALUES(outcome), close_time=VALUES(close_time), sl=VALUES(sl),
	    tp1=VALUES(tp1), tp2=VALUES(tp2), tp3=VALUES(tp3),
	    legs=VALUES(legs), filled=VALUES(filled), realized=VALUES(realized),
	    be_hit=VALUES(be_hit), be_price=VALUES(be_price), max_gain=VALUES(max_gain),
	    max_dd=VALUES(max_dd), peak_ms=VALUES(peak_ms)`,
		t.ID, book, t.Coin, t.Dir, t.Score, t.Entry, t.TP, t.SL, t.Cur, t.PnLPct,
		t.Status, t.Outcome, t.OpenTime.UnixMilli(), ct, t.OI, t.CVD, t.Funding,
		t.TP1, t.TP2, t.TP3, t.Legs, t.Filled, t.Realized, t.BEHit, t.BEPrice, t.MaxGain,
		t.OI1h, t.CVD1h, t.LongAcct, t.Chg24, t.SurgeX, t.BTC1h, t.Vol24,
		t.WickPct, t.EMADist, t.BarATR, t.SpikeX, t.BTC15m,
		t.Ema200Dist, t.BtcEma200, t.Breadth, t.MaxDD, t.PeakMs, t.High24Dist, t.BTC4h, t.BTC24h, t.RSI14)
}

// deleteTrade 刪掉一筆(獵戶座撤掉的待觸發計畫)。
func (db *DB) deleteTrade(id string) {
	db.sql.Exec(`DELETE FROM paper_trades WHERE id=?`, id)
}

// fillTrade 寫入計畫成交時才定下來的欄位(進場價、進場時間、止盈);upsertTrade 的 UPDATE 不會動這幾欄。
func (db *DB) fillTrade(t *PaperTrade) {
	db.sql.Exec(`UPDATE paper_trades SET entry=?, open_time=?, tp=? WHERE id=?`, t.Entry, t.OpenTime.UnixMilli(), t.TP, t.ID)
}

func (db *DB) insertLiquidation(r LiqRow) {
	db.sql.Exec(`INSERT INTO liquidations(ts,coin,side,px,usd) VALUES(?,?,?,?,?)`,
		r.Time, r.Coin, r.Side, r.Px, r.USD)
}

// recentLiquidations loads persisted liquidations at/after cut (unix ms), oldest
// first — used to warm the in-memory feed on startup so the 4h/24h heat windows
// are populated immediately after a restart instead of only accruing forward.
func (db *DB) recentLiquidations(cut int64) []LiqRow {
	rows, err := db.sql.Query(`SELECT ts,coin,side,px,usd FROM liquidations WHERE ts>=? ORDER BY ts ASC`, cut)
	if err != nil {
		return nil
	}
	defer rows.Close()
	var out []LiqRow
	for rows.Next() {
		var r LiqRow
		if err := rows.Scan(&r.Time, &r.Coin, &r.Side, &r.Px, &r.USD); err == nil {
			out = append(out, r)
		}
	}
	return out
}

// clearTrades deletes every simulated trade for one strategy book (admin reset).
func (db *DB) clearTrades(book string) { db.sql.Exec(`DELETE FROM paper_trades WHERE book=?`, book) }

// clearClosedTrades deletes only the CLOSED trades of a book, keeping open positions.
func (db *DB) clearClosedTrades(book string) {
	db.sql.Exec(`DELETE FROM paper_trades WHERE book=? AND status='closed'`, book)
}

func (db *DB) loadTrades(book string) []*PaperTrade {
	rows, err := db.sql.Query(`SELECT id,coin,dir,score,entry,tp,sl,cur,pnl_pct,status,outcome,open_time,close_time,oi,cvd,funding,tp1,tp2,tp3,legs,filled,realized,be_hit,be_price,max_gain,
	  oi_1h,cvd_1h,long_acct,chg_24,surge_x,btc_1h,vol_24,wick_pct,ema_dist,bar_atr,spike_x,btc_15m,
	  after_1h,after_2h,after_4h,after_8h,ema200_dist,btc_ema200,breadth,after_16h,after_24h,max_dd,peak_ms,high24_dist,btc_4h,btc_24h,rsi14
	  FROM paper_trades WHERE book=? ORDER BY open_time ASC`, book)
	if err != nil {
		return nil
	}
	defer rows.Close()
	var out []*PaperTrade
	for rows.Next() {
		t := &PaperTrade{}
		var ot, ct int64
		var a1, a2, a4, a8, a16, a24 sql.NullFloat64
		if err := rows.Scan(&t.ID, &t.Coin, &t.Dir, &t.Score, &t.Entry, &t.TP, &t.SL,
			&t.Cur, &t.PnLPct, &t.Status, &t.Outcome, &ot, &ct, &t.OI, &t.CVD, &t.Funding,
			&t.TP1, &t.TP2, &t.TP3, &t.Legs, &t.Filled, &t.Realized, &t.BEHit, &t.BEPrice, &t.MaxGain,
			&t.OI1h, &t.CVD1h, &t.LongAcct, &t.Chg24, &t.SurgeX, &t.BTC1h, &t.Vol24,
			&t.WickPct, &t.EMADist, &t.BarATR, &t.SpikeX, &t.BTC15m, &a1, &a2, &a4, &a8,
			&t.Ema200Dist, &t.BtcEma200, &t.Breadth, &a16, &a24, &t.MaxDD, &t.PeakMs, &t.High24Dist, &t.BTC4h, &t.BTC24h, &t.RSI14); err != nil {
			continue
		}
		t.After1h, t.After2h, t.After4h, t.After8h = nullPtr(a1), nullPtr(a2), nullPtr(a4), nullPtr(a8)
		t.After16h, t.After24h = nullPtr(a16), nullPtr(a24)
		t.OpenTime = time.UnixMilli(ot).UTC()
		if ct > 0 {
			tt := time.UnixMilli(ct).UTC()
			t.CloseTime = &tt
		}
		// 統一顯示/統計口徑:已平倉的損益一律用『鎖住的獲利階梯』(settledPnL)重算,
		// 讓歷史(舊的加權混合值)也切換過來。冪等 —— t.Cur 已是出場價;單段書 Legs=0
		// → 就是 pnl(entry, 出場價),不變。
		if t.Status == "closed" {
			t.PnLPct = round2(settledPnL(t, t.Cur))
		}
		out = append(out, t)
	}
	return out
}

// ── 完全跟隨(follow)追蹤表:重啟後續管 ─────────────────────────────────────

func (db *DB) saveFollow(fp *followPos) {
	if db.sql == nil {
		return
	}
	h := 0
	if fp.Hedge {
		h = 1
	}
	db.sql.Exec(`INSERT INTO bitunix_follows
	  (trade_id,acct,symbol,pos_id,dir,factor,orig_qty,base_prec,quote_prec,hedge,filled)
	  VALUES(?,?,?,?,?,?,?,?,?,?,?)
	  ON DUPLICATE KEY UPDATE symbol=VALUES(symbol), pos_id=VALUES(pos_id), dir=VALUES(dir),
	    factor=VALUES(factor), orig_qty=VALUES(orig_qty), base_prec=VALUES(base_prec),
	    quote_prec=VALUES(quote_prec), hedge=VALUES(hedge), filled=VALUES(filled)`,
		fp.TradeID, fp.Acct, fp.Symbol, fp.PosID, fp.Dir, fp.Factor, fp.OrigQty,
		fp.BasePrec, fp.QuotePrec, h, fp.Filled)
}

func (db *DB) updateFollowFilled(tradeID, acct string, addW float64) {
	if db.sql == nil {
		return
	}
	db.sql.Exec(`UPDATE bitunix_follows SET filled=filled+? WHERE trade_id=? AND acct=?`, addW, tradeID, acct)
}

func (db *DB) deleteFollow(tradeID, acct string) {
	if db.sql == nil {
		return
	}
	db.sql.Exec(`DELETE FROM bitunix_follows WHERE trade_id=? AND acct=?`, tradeID, acct)
}

func (db *DB) loadFollows() []*followPos {
	if db.sql == nil {
		return nil
	}
	rows, err := db.sql.Query(`SELECT trade_id,acct,symbol,pos_id,dir,factor,orig_qty,base_prec,quote_prec,hedge,filled FROM bitunix_follows`)
	if err != nil {
		return nil
	}
	defer rows.Close()
	var out []*followPos
	for rows.Next() {
		fp := &followPos{}
		var h int
		if rows.Scan(&fp.TradeID, &fp.Acct, &fp.Symbol, &fp.PosID, &fp.Dir, &fp.Factor,
			&fp.OrigQty, &fp.BasePrec, &fp.QuotePrec, &h, &fp.Filled) == nil {
			fp.Hedge = h == 1
			out = append(out, fp)
		}
	}
	return out
}
