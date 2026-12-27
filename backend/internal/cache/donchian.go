package cache

import (
	"fmt"
	"log"
	"math"
	"runtime/debug"
	"sort"
	"time"

	"datahunter/internal/exchange"
)

// donchian.go — 唐奇安長通道突破(1h,多空都做)。規則照回測程式碼:
//
//	進場  這根 1H 收盤 > 前 168 根最高價(不含這根)→ 下一根開盤做多;< 前 168 根最低價 → 做空
//	      只看收盤;同一個幣同時只持有一個方向,不加碼
//	出場  先碰到哪個用哪個:
//	      ① 通道出場:多單收盤 < 前 12 根最低價(空單 > 前 12 根最高價)→ 下一根開盤平倉
//	      ② 初始停損(固定不移動):進場價 ∓ 3 × ATR(24),ATR 是訊號那根往前 24 根真實波幅的平均;
//	         盤中觸價就出場,跳空越過停損價以開盤價成交
//	      沒有固定止盈。平倉的同一根如果剛好反向突破,可以馬上反手。
//
// 另外記給「之後調整止盈止損」用的資料:最大獲利 + 它出現的時間、最大回撤(進場後最不利的位置)
// —— 用 K 線從進場那根算到出場那根,盤中再用即時價補;頁面換算成 R(= 進場到停損的距離)。
// 持倉另外顯示目前的 ATR(24) 和通道出場價(只放記憶體,每小時更新)。
//
// 唐奇安v2(donchianv2)= 同一套進場 / 初始停損 / 12 根通道出場,再多一條「吊燈停利 3 × ATR」,先到先出:
//
//	每根 1H 收盤:多單收盤 < 進場後最高收盤 − 3 × ATR(24) → 下一根開盤平倉(記 chandelier)
//	              空單收盤 > 進場後最低收盤 + 3 × ATR(24) → 下一根開盤平倉
//	只看收盤(不看盤中高低點);ATR(24) 每根重算、用那根收盤時的最新值;同一根也碰到通道出場就記 channel。
//	持倉超過 1h K 快取的範圍時(約 7 天),另外從進場前 25 根開始抓整段 1h K,進場後的最高 / 最低收盤才不會漏。
//
// 唐奇安v3(donchianv3)= 成交額前 30 的加密幣,1H:
//
//	進場  收盤突破前 336 根最高(或跌破最低),而且突破前的通道寬度((336 根最高 − 最低)÷ 收盤)
//	      低於過去 2000 根通道寬度的中位數(盤整夠窄才算),而且同方向 48 小時內沒被初始停損打掉過
//	      → 下一根開盤進場
//	停損  初始停損 3 × ATR(24)
//	出場  24 根通道出場 + 吊燈停利 4 × ATR(24),先到先出(規則同 v2,只是參數不同)
//	需要約 2340 根 1h K:每個幣開機時抓一次長歷史(每分鐘最多 8 個幣),之後每小時用共用的 1h K 快取接上。
//
// 唐奇安v4(donchianv4)= v2(168 根突破、3×ATR 初始停損、12 根通道 + 吊燈 3×ATR)再加:
//
//	進場濾網  ① 突破那根 K 的全距 ≤ 2.2 × 突破前的 ATR(24)(暴拉 / 暴跌那種大 K 不追)
//	          ② 突破前 24 小時順向漲跌 ≤ 11%(做多看漲幅、做空看跌幅;已經噴過一段的不追)
//	漸進鎖利  最大獲利(盤中最有利價)到過 2R → 停損移到最大獲利的 30%;到過 +15% → 40%;+30% → 60%;
//	          +50% → 75%;+80% → 80%。停損只往有利方向移,盤中碰到就出(記 lock)。
//	          重播時每根收盤後更新、下一根生效;盤中另由 20 秒即時價檢查(用目前最大獲利,立即生效)。
//	規則來自 backtest/donchian_exit 的回測(11/04~11/14,403 筆實際單)。
//
// 唐奇安v5(donchianv5)= v2 的 168 根突破,進場濾網改成「二選一」,出場同 v4(漸進鎖利):
//
//	進場濾網  ① 突破 K 全距 ≤ 2.5 × 突破前 ATR(24)(緩漲型的突破)
//	          或 ② 突破前 72 根順向漲跌 ≥ 15%(已經在走的強勢幣再突破 —— 回測裡大單幾乎都來自這群)
//	          兩個都不符合(之前沒怎麼動、突然一根暴拉)才不進,這種最常是拉高出貨
//	回測(11/04~11/14,403 筆):12 筆最高到過 +50% 的大單全部會進,總 +160R、回落 −6R(v2 +90R / −57R)
//
// 唐奇安v6(donchianv6)= v2 的進場(不加濾網),停損上限 10%,出場加 v6 鎖利(目標:賺過的單最少留 +5%):
//
//	停損      3 × ATR(24),但離進場超過 10% 就改成進場 ∓ 10%
//	v6 鎖利   最大獲利到過 +10% → 停損移到 +5.5%;之後每多 1%(到 +15%)再往上 0.5%(+15% 時 +8%);
//	          到過 +20% → 鎖最大獲利的 55%;到過 +30% 以上 → 鎖 75%。取最緊的,只往有利方向移,盤中觸價出
//	其他      v2 的 12 根通道 + 吊燈 3×ATR 保留;鎖利出場後同幣同方向 48 小時冷卻(同 v4 / v5)
//	回測(11/04~11/18,453 筆,每筆同倉位):+472%、回落 −163%(v2 +336% / −448%),到過 +10% 的單 94% 出場 ≥ +5%
//
// 唐奇安v7(donchianv7)= v6 全部規則 + 散戶過濾:
//
//	進場前 24 小時,散戶多空帳戶比(Binance globalLongShortAccountRatio,5 分鐘)往我們的方向變動
//	超過 5%(log(多/空) 的變化 > 0.05,例如做多時多空比 1.50 → 1.58)就不進 —— 散戶已經追進同一邊,
//	突破後沒人接,最常從進場那根開始回落。反過來散戶還在做反方向時,突破會逼他們停損(軋空 / 軋多)。
//	抓不到資料(新幣、API 失敗)照常進場,跟回測的處理一樣。
//	回測(11/04~11/18,453 筆,出場都用 v6):+614%、回落 −123%(v6 +472% / −174%),≥ +20% 的 14 筆大單全部保留;
//	多 / 空分開、排除同小時大量同向訊號後也都變好,門檻 3%~8% 都比 v6 好
//
// 實作:每小時收盤後處理一次(交易所新棒還沒生成的幣,下一分鐘再補)。持倉用 K 線從進場那根「重播」
// 停損 / 通道出場 —— 結果只由 K 線決定,重複跑也一樣,停機期間該出場的開機後照樣補出場;
// 新進場只看最新一根已收的 K,開機第一輪只管持倉、不進場。盤中另由 DonchianMarkTick 每 20 秒
// 用即時價檢查停損(掛停損單的效果)。觀察用,observeOnlyBooks 保證不會跟實單。
const (
	dcV3EntryN    = 336  // v3 進場通道:前 336 根(14 天)
	dcV3WidthN    = 2000 // v3 通道寬度的中位數:看過去 2000 根
	dcV3ExitN     = 24   // v3 出場通道:前 24 根
	dcV3ChandK    = 4.0  // v3 吊燈停利:4 × ATR
	dcV3StopCool  = 48 * dcBarMs
	dcV3TopN      = 30   // v3 幣池:成交額前 30
	dcV3Keep      = 2600 // v3 每個幣留幾根 1h 歷史
	dcV3LoadPerMn = 8    // v3 每分鐘最多抓幾個幣的長歷史
)

const (
	dcV4MaxBarATR = 2.2  // v4:突破 K 全距 ≤ 2.2 × ATR(24)
	dcV4MaxRunPct = 11.0 // v4:突破前 24 根順向漲跌 ≤ 11%
	dcV5MaxBarATR = 2.5  // v5:突破 K 全距 ≤ 2.5 × ATR(24)……
	dcV5MinRun72  = 15.0 // ……或突破前 72 根順向漲跌 ≥ 15%
)

// dcLockStep:最大獲利到過 at(R 或 %)之後,停損移到最大獲利的 keep。
type dcLockStep struct{ at, keep float64 }

// dcLockSched:一本書的鎖利階梯(都用最大獲利 mfe 判斷,幾階同時成立取最緊的):
//
//	R      到過幾 R → 鎖住最大獲利的幾成
//	Pct    到過幾 % → 鎖住最大獲利的幾成
//	Floor  到過幾 % → 停損至少移到 +幾 %(固定的獲利位置,keep 欄位放 %)
type dcLockSched struct{ R, Pct, Floor []dcLockStep }

var (
	dcV4LockR   = []dcLockStep{{2, 0.3}}
	dcV4LockPct = []dcLockStep{{15, 0.4}, {30, 0.6}, {50, 0.75}, {80, 0.8}}
	dcV4Lock    = &dcLockSched{R: dcV4LockR, Pct: dcV4LockPct} // v4 / v5
	dcV6Lock    = &dcLockSched{                                // v6
		Floor: []dcLockStep{{10, 5.5}, {11, 6}, {12, 6.5}, {13, 7}, {14, 7.5}, {15, 8}},
		Pct:   []dcLockStep{{20, 0.55}, {30, 0.75}},
	}
)

const dcV6MaxSLPct = 10.0 // v6:停損離進場最多 10%

const dcV7MaxRetailShift = 0.05 // v7:進場前 24h 散戶 log(多/空) 往同方向變動超過這個就不進

// 唐奇安v8 = v6 + 提早保護:最大獲利到過 +3% → 停損移到 +0.2%(保本)、+5% → +2%、+8% → +4%,
// 之後接 v6 的底線(+10% → +5.5% … +15% → +8%)與鎖利(+20% 鎖 55%、+30% 鎖 75%)。
// 保護線只在每小時收盤後更新(用已收 K 的最大獲利),盤中只檢查有沒有碰到 —— 跟回測一致,
// 不會因為盤中一根插針碰到 +3% 又回落就被保本洗掉。
// 回測(v2 實際進場 11/09~12/03,670 筆,扣 0.1%):+567%、回落 −155%、勝率 66%
// (v6 +228% / −347%);11/09~19、11/19~27、11/27~12/03 三段都比 v6 好;三道門檻各前後調整(10 組)都在 +556%~+634%(未扣費)。
//
// 唐奇安v9 = v8 + 進場只做「盤整夠窄」的突破:突破前 168 根(7 天)的最高 / 最低價差 ≤ 25%。
// 回測(同上):327 筆、每筆 +1.18%(v8 +0.85%)、回落 −81%,三段都是正的(+333 / +24 / +28);門檻 20% 也三段都正。
// 代價是單量少一半、≥ +20% 的大單變少(13 → 4)。
var dcV8Lock = &dcLockSched{
	Floor: []dcLockStep{{3, 0.2}, {5, 2}, {8, 4}, {10, 5.5}, {11, 6}, {12, 6.5}, {13, 7}, {14, 7.5}, {15, 8}},
	Pct:   []dcLockStep{{20, 0.55}, {30, 0.75}},
}

const dcV9MaxWidthPct = 25.0 // v9:突破前 7 天通道寬度(最高 / 最低 − 1)上限 %

// 唐奇安v10 = v8 + 做多大盤過濾:成交額前 200 幣裡,24 小時上漲的超過 60% 就不做多(做空不受影響)——
// 大家一起漲時的做多突破多半是被大盤帶上去的,突破後沒有自己的買盤。
// 回測(v2 / v8 實際進場 11/09~12/27,1h K 重播 v8 出場、扣 0.1%),被擋掉的多單 11/09~12/04 95 筆 −121%、
// 12/06~12/27 177 筆 −139%;留下的 +112% / +44%;門檻 50%~70% 方向都一樣。規則是看過這段資料才找到的,要看上線後。
const (
	dcV10MaxUpPct = 60.0 // v10:24h 上漲的幣超過這個比例 % 就不做多
	dcV10MinCoins = 100  // v10:這小時的 1h K 至少要有這麼多幣才算得準;不夠就不做多
)

const (
	dcEntryN = 168 // 進場通道:前 168 根(7 天)
	dcExitN  = 12  // 出場通道:前 12 根(12 小時)
	dcATRN   = 24  // ATR 根數
	dcATRK   = 3.0 // 停損 = 進場 ∓ 3 × ATR
	dcBarMs  = 3600_000
	dcKlines = 200 // 168 + 24 + 餘裕;最後一根是還在走的(它的開盤 = 「下一根開盤」成交價)
)

func (s *Store) newDonchianBook() *microBook {
	b := &microBook{name: "donchian", tf: "1h", barSec: 3600, klimit: dcKlines, keep: 500, wideMark: true}
	b.universe = s.wideUniverse
	return b
}

func (s *Store) newDonchianV2Book() *microBook {
	b := s.newDonchianBook()
	b.name = "donchianv2"
	return b
}

func (s *Store) newDonchianV6Book() *microBook {
	b := s.newDonchianBook()
	b.name = "donchianv6"
	return b
}

func (s *Store) newDonchianV8Book() *microBook {
	b := s.newDonchianBook()
	b.name = "donchianv8"
	return b
}

func (s *Store) newDonchianV9Book() *microBook {
	b := s.newDonchianBook()
	b.name = "donchianv9"
	return b
}

func (s *Store) newDonchianV10Book() *microBook {
	b := s.newDonchianBook()
	b.name = "donchianv10"
	return b
}

func (s *Store) newDonchianV7Book() *microBook {
	b := s.newDonchianBook()
	b.name = "donchianv7"
	return b
}

func (s *Store) newDonchianV5Book() *microBook {
	b := s.newDonchianBook()
	b.name = "donchianv5"
	return b
}

func (s *Store) newDonchianV4Book() *microBook {
	b := s.newDonchianBook()
	b.name = "donchianv4"
	return b
}

func (s *Store) newDonchianV3Book() *microBook {
	b := s.newDonchianBook()
	b.name = "donchianv3"
	b.universe = s.dcV3Universe
	return b
}

// dcV3Universe = 寬幣池(已依成交額由大到小、只留加密幣)的前 30。
func (s *Store) dcV3Universe() []string {
	u := s.wideUniverse()
	if len(u) > dcV3TopN {
		u = u[:dcV3TopN]
	}
	return u
}

// dcRunner 是一本唐奇安書 + 它的每小時排程與出場參數:exitN = 出場通道根數;chandK = 吊燈停利幾倍 ATR(0 = 沒有);
// v3 = 用 v3 的進場(336 根 + 通道寬度 + 48h 停損冷卻)和長歷史;v4 = v2 + 進場濾網 + 漸進鎖利。
type dcRunner struct {
	b       *microBook
	eng     *hourEngine
	exitN   int
	chandK  float64
	v3      bool
	v4      bool         // v4 進場濾網
	v5      bool         // v5 進場濾網
	lock    *dcLockSched // 漸進鎖利階梯(nil = 沒有;v4 / v5 / v6)
	slCap   float64      // 初始停損離進場最多幾 %(0 = 不限;v6 / v7)
	retail  bool         // v7:進場前 24h 散戶多空比往同方向擠就不進
	atClose bool         // v8 / v9:鎖利 / 保護線只在每小時收盤後更新(盤中只檢查碰到沒有)
	v9      bool         // v9 進場濾網:突破前 7 天通道寬度 ≤ 25%
	upMax   float64      // v10:24h 上漲的幣超過這個 % 就不做多(0 = 不看)
	retired bool         // 已停用(v4 / v5 2026-12-04;v3 / v6 / v7 / v9 2026-12-27):不再進場,持倉照常管理到出場
}

func (s *Store) dcRunners() []dcRunner {
	var out []dcRunner
	if s.donchianBook != nil && s.dcEng != nil {
		out = append(out, dcRunner{b: s.donchianBook, eng: s.dcEng, exitN: dcExitN})
	}
	if s.donchianV2Book != nil && s.dcEng2 != nil {
		out = append(out, dcRunner{b: s.donchianV2Book, eng: s.dcEng2, exitN: dcExitN, chandK: dcATRK})
	}
	if s.donchianV3Book != nil && s.dcEng3 != nil {
		out = append(out, dcRunner{b: s.donchianV3Book, eng: s.dcEng3, exitN: dcV3ExitN, chandK: dcV3ChandK, v3: true, retired: true})
	}
	if s.donchianV4Book != nil && s.dcEng4 != nil {
		out = append(out, dcRunner{b: s.donchianV4Book, eng: s.dcEng4, exitN: dcExitN, chandK: dcATRK, v4: true, lock: dcV4Lock, retired: true})
	}
	if s.donchianV5Book != nil && s.dcEng5 != nil {
		out = append(out, dcRunner{b: s.donchianV5Book, eng: s.dcEng5, exitN: dcExitN, chandK: dcATRK, v5: true, lock: dcV4Lock, retired: true})
	}
	if s.donchianV6Book != nil && s.dcEng6 != nil {
		out = append(out, dcRunner{b: s.donchianV6Book, eng: s.dcEng6, exitN: dcExitN, chandK: dcATRK, lock: dcV6Lock, slCap: dcV6MaxSLPct, retired: true})
	}
	if s.donchianV7Book != nil && s.dcEng7 != nil {
		out = append(out, dcRunner{b: s.donchianV7Book, eng: s.dcEng7, exitN: dcExitN, chandK: dcATRK, lock: dcV6Lock, slCap: dcV6MaxSLPct, retail: true, retired: true})
	}
	if s.donchianV8Book != nil && s.dcEng8 != nil {
		out = append(out, dcRunner{b: s.donchianV8Book, eng: s.dcEng8, exitN: dcExitN, chandK: dcATRK, lock: dcV8Lock, slCap: dcV6MaxSLPct, atClose: true})
	}
	if s.donchianV9Book != nil && s.dcEng9 != nil {
		out = append(out, dcRunner{b: s.donchianV9Book, eng: s.dcEng9, exitN: dcExitN, chandK: dcATRK, lock: dcV8Lock, slCap: dcV6MaxSLPct, atClose: true, v9: true, retired: true})
	}
	if s.donchianV10Book != nil && s.dcEng10 != nil {
		out = append(out, dcRunner{b: s.donchianV10Book, eng: s.dcEng10, exitN: dcExitN, chandK: dcATRK, lock: dcV8Lock, slCap: dcV6MaxSLPct, atClose: true, upMax: dcV10MaxUpPct})
	}
	return out
}

// wideUniverse = 成交額前 200(與 EMA200 監控 / 爆發雷達同一批,已排除穩定幣)扣掉代幣化股票 / 商品。
// 剛開機爆量脈搏還沒掃到行情時,先用銀河 top-80 頂著。
func (s *Store) wideUniverse() []string {
	base := s.e2Universe()
	if len(base) == 0 {
		base = s.emaCoins()
	}
	var out []string
	for _, c := range base {
		if s.cryptoOnly(c, nil) {
			out = append(out, c)
		}
	}
	return out
}

// hourEngine 是「每小時收盤後處理一次」的排程狀態(唐奇安 / 波動突破共用)。只在單一 ticker goroutine 用。
type hourEngine struct {
	bucket int64           // 處理到哪一個小時
	seeded bool            // 開機第一輪(只管持倉、不進場)跑過了沒
	boot   bool            // 這一小時是不是開機第一輪
	pend   map[string]bool // 這一小時還沒處理到的幣(交易所新棒還沒生成 → 下一分鐘再試)
	drop   int             // 上一次放棄時還有幾個幣沒處理到(記 log 用)
	st     DCDiag          // 這一小時的處理紀錄(頁面顯示)
}

// due 回傳這一分鐘要處理的幣;新的一小時重新排入整個宇宙 + 持倉幣。過了 10 分鐘還沒生成的就放棄這一小時。
func (e *hourEngine) due(now time.Time, coins func() []string) []string {
	bkt := now.Unix() / 3600
	if bkt != e.bucket {
		e.bucket = bkt
		e.boot = !e.seeded
		e.seeded = true
		e.pend = map[string]bool{}
		for _, c := range coins() {
			e.pend[c] = true
		}
		e.st = DCDiag{Hour: bkt * 3600_000, Coins: len(e.pend), Boot: e.boot}
	} else if now.Unix()-bkt*3600 > 600 {
		if len(e.pend) > 0 {
			e.drop = len(e.pend)
		}
		e.pend = nil
	}
	out := make([]string, 0, len(e.pend))
	for c := range e.pend {
		out = append(out, c)
	}
	return out
}

// hourBars 抓 1h K,切成已收的 + 還在走的那根。
// 同一小時第一次抓到「新的一根已生成」的資料就記住,這一小時內所有唐奇安版本 / 波動突破 / 型態掃描都用同一份,
// 不再各自重抓:①排在後面的版本不會因為 90 秒快取過期、交易所限流而抓不到(v2 有進、v6 沒進);②請求量少很多。
// ok=false:抓不到,或交易所還沒生成新的一根(剛收的那根還被當成「還在走」)→ 下一分鐘再試。
func (s *Store) hourBars(coin string, now time.Time) (closed []exchange.Candle, forming *exchange.Candle, ok bool) {
	cur := now.UnixMilli() / dcBarMs * dcBarMs
	s.dcHourMu.Lock()
	if s.dcHourBkt != cur {
		s.dcHourBkt, s.dcHourBars = cur, map[string][]exchange.Candle{}
	}
	cs, hit := s.dcHourBars[coin]
	s.dcHourMu.Unlock()
	if !hit {
		v, err := s.candleCache.get(fmt.Sprintf("%s|1h|%d", coin, dcKlines), func() (any, error) {
			return s.ex.BinanceKlines(coin+"USDT", "1h", dcKlines)
		})
		if err != nil {
			return nil, nil, false
		}
		cs = v.([]exchange.Candle)
		if len(cs) < 2 || cs[len(cs)-1].Ts != cur {
			return nil, nil, false
		}
		s.dcHourMu.Lock()
		if s.dcHourBkt == cur {
			s.dcHourBars[coin] = cs
		}
		s.dcHourMu.Unlock()
	}
	last := cs[len(cs)-1]
	return cs[:len(cs)-1], &last, true
}

// dcUpPct:寬幣池(成交額前 200)裡,最新一根已收 1h 收盤高於 24 小時前收盤的比例 %。
// 用這一小時共用的 1h K(排在前面的 v1 / v2 / v8 已經抓好),不另外發請求。幣數不夠 → ok=false。
func (s *Store) dcUpPct(coins []string, now time.Time) (pct float64, ok bool) {
	s.dcHourMu.Lock()
	defer s.dcHourMu.Unlock()
	if s.dcHourBkt != now.UnixMilli()/dcBarMs*dcBarMs {
		return 0, false
	}
	up, n := 0, 0
	for _, c := range coins {
		cs := s.dcHourBars[c] // 最後一根是還在走的
		if len(cs) < 26 {
			continue
		}
		n++
		if cs[len(cs)-2].Close > cs[len(cs)-26].Close {
			up++
		}
	}
	if n < dcV10MinCoins {
		return 0, false
	}
	return float64(up) / float64(n) * 100, true
}

func donchianCoins(b *microBook) []string {
	coins := b.universe()
	seen := map[string]bool{}
	for _, c := range coins {
		seen[c] = true
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	for _, tr := range b.trades {
		if tr.Status == "open" && !seen[tr.Coin] { // 掉出宇宙的持倉幣也要繼續管
			seen[tr.Coin] = true
			coins = append(coins, tr.Coin)
		}
	}
	return coins
}

// DonchianTick 每分鐘由 main 呼叫:整點收盤後處理出場、新進場(唐奇安、唐奇安v2 依序跑,共用 1h K 快取)。
func (s *Store) DonchianTick() {
	for _, r := range s.dcRunners() {
		func() {
			defer func() { // 一本書出錯不能拖垮其他版本(也不能讓整個伺服器掛掉)
				if p := recover(); p != nil {
					log.Printf("⚠️ 策略[%s] 每小時處理出錯,這本這一輪略過:%v\n%s", r.b.name, p, debug.Stack())
					r.eng.st.Err = fmt.Sprint(p)
					if r.b.mu.TryLock() { // 出錯時鎖應該已放掉;萬一沒放,不能在這裡卡死
						r.b.mu.Unlock()
						s.dcSaveDiag(r)
					} else {
						log.Printf("⚠️ 策略[%s] 出錯後鎖沒有放掉", r.b.name)
					}
				}
			}()
			s.dcTick(r)
		}()
	}
}

// dcOpenTrade 回這本書在 coin 上的持倉(沒有就 nil)。
func dcOpenTrade(b *microBook, coin string) *PaperTrade {
	b.mu.Lock()
	defer b.mu.Unlock()
	for _, tr := range b.trades {
		if tr.Coin == coin && tr.Status == "open" {
			return tr
		}
	}
	return nil
}

// dcBarsFor 抓 coin 的 1h K。v2 的持倉如果進場那根往前不到 25 根(持倉超過快取範圍),
// 改抓「進場前 25 根 → 現在」整段,吊燈停利的最高 / 最低收盤和 ATR 才完整。抓不到就退回一般範圍。
func (s *Store) dcBarsFor(r dcRunner, coin string, now time.Time, loads *int) ([]exchange.Candle, *exchange.Candle, bool) {
	if r.v3 {
		return s.dcV3Bars(r, coin, now, loads)
	}
	closed, forming, ok := s.hourBars(coin, now)
	if !ok || r.chandK <= 0 || len(closed) == 0 {
		return closed, forming, ok
	}
	open := dcOpenTrade(r.b, coin)
	need := int64(dcATRN+1) * dcBarMs
	if open == nil || open.OpenTime.UnixMilli()-closed[0].Ts >= need || s.ex == nil {
		return closed, forming, ok
	}
	start := open.OpenTime.UnixMilli() - need
	cur := now.UnixMilli() / dcBarMs * dcBarMs
	v, err := s.candleCache.get(fmt.Sprintf("%s|1h|from%d|%d", coin, start, cur), func() (any, error) {
		return s.ex.BinanceKlinesRange(coin+"USDT", "1h", start, 0, 1500)
	})
	if err != nil {
		return closed, forming, ok
	}
	cs := v.([]exchange.Candle)
	if n := len(cs); n < 2 || cs[n-1].Ts != cur {
		return closed, forming, ok
	}
	last := cs[len(cs)-1]
	return cs[:len(cs)-1], &last, true
}

// dcV3Bars 回 coin 的長 1h 歷史(約 2600 根已收 + 還在走的那根)。平常用共用的 1h K 快取(200 根)接在記憶體裡的
// 歷史後面;歷史還沒有 / 接不上(斷掉超過快取範圍)就重抓一次長歷史,每分鐘最多 dcV3LoadPerMn 個幣。
// 抓不到時:有持倉就先用 200 根照樣管出場;沒持倉回 ok=false,下一分鐘再試。
func (s *Store) dcV3Bars(r dcRunner, coin string, now time.Time, loads *int) ([]exchange.Candle, *exchange.Candle, bool) {
	closed, forming, ok := s.hourBars(coin, now)
	if !ok || len(closed) == 0 {
		return nil, nil, false
	}
	if s.dcV3Hist == nil {
		s.dcV3Hist = map[string][]exchange.Candle{}
	}
	h := s.dcV3Hist[coin]
	if len(h) == 0 || h[len(h)-1].Ts < closed[0].Ts-dcBarMs {
		h = nil
		if s.ex != nil && *loads < dcV3LoadPerMn {
			*loads++
			h = s.dcV3Load(coin, now)
		}
		if len(h) == 0 {
			if dcOpenTrade(r.b, coin) != nil {
				return closed, forming, true
			}
			return nil, nil, false
		}
	}
	for _, c := range closed {
		if c.Ts > h[len(h)-1].Ts {
			h = append(h, c)
		}
	}
	if len(h) > dcV3Keep {
		h = append([]exchange.Candle(nil), h[len(h)-dcV3Keep:]...)
	}
	s.dcV3Hist[coin] = h
	return h, forming, true
}

// dcV3Load 從現在往前 dcV3Keep 根開始抓 1h K(每次最多 1500 根,抓兩次),只留已收的。
func (s *Store) dcV3Load(coin string, now time.Time) []exchange.Candle {
	cur := now.UnixMilli() / dcBarMs * dcBarMs
	from := cur - int64(dcV3Keep)*dcBarMs
	var out []exchange.Candle
	for k := 0; k < 3 && from < cur; k++ {
		cs, err := s.ex.BinanceKlinesRange(coin+"USDT", "1h", from, 0, 1500)
		if err != nil {
			return nil
		}
		for _, c := range cs {
			if c.Ts < cur && (len(out) == 0 || c.Ts > out[len(out)-1].Ts) {
				out = append(out, c)
			}
		}
		if len(cs) < 1500 || len(out) == 0 {
			break
		}
		from = out[len(out)-1].Ts + dcBarMs
	}
	return out
}

// dcV3Width 回突破前那根(closed[n-2])的通道寬度,以及過去 dcV3WidthN 根通道寬度的中位數。
// 通道寬度 = (前 336 根最高 − 最低)÷ 那根收盤。資料不足 ok=false。
func dcV3Width(closed []exchange.Candle) (w, med float64, ok bool) {
	n := len(closed)
	j1 := n - 2
	j0 := j1 - dcV3WidthN + 1
	if j0-dcV3EntryN+1 < 0 {
		return 0, 0, false
	}
	ws := make([]float64, 0, dcV3WidthN)
	for j := j0; j <= j1; j++ {
		hh, ll := closed[j].High, closed[j].Low
		for _, c := range closed[j-dcV3EntryN+1 : j] {
			hh, ll = max(hh, c.High), min(ll, c.Low)
		}
		if closed[j].Close <= 0 {
			return 0, 0, false
		}
		ws = append(ws, (hh-ll)/closed[j].Close)
	}
	w = ws[len(ws)-1]
	sort.Float64s(ws)
	m := len(ws) / 2
	med = ws[m]
	if len(ws)%2 == 0 {
		med = (ws[m-1] + ws[m]) / 2
	}
	return w, med, true
}

// dcSignalV3:收盤突破前 336 根 + 突破前通道寬度 < 過去 2000 根的中位數。
func dcSignalV3(closed []exchange.Candle, forming *exchange.Candle) (dir string, entry, sl float64, ok bool) {
	dir, entry, sl, ok = dcSignalN(closed, forming, dcV3EntryN)
	if !ok {
		return
	}
	if w, med, wok := dcV3Width(closed); !wok || w >= med {
		return "", 0, 0, false
	}
	return
}

// dcStoppedRecently:這本書同幣同方向,在 at 之前 48 小時內有沒有被初始停損(sl)打掉過。
func dcStoppedRecently(trades []*PaperTrade, coin, dir string, at int64) bool {
	return dcClosedRecently(trades, coin, dir, "sl", at, dcV3StopCool)
}

// dcLockCool:v4 / v5 鎖利出場後,同幣同方向冷卻多久才能再進場。
// 實盤發現:鎖利先出場後,同一波行情再突破一次就又追進去(v1 / v2 那時還抱著第一筆、不會重進),
// 11/16~11/19 這種重新進場 7 筆只有 1 筆賺、合計 −93%。回測是拿 v1 / v2 的單重播,看不到這種情況。
const dcLockCool = 48 * dcBarMs

// dcClosedRecently:同幣同方向、出場碼 outcome 的單,在 at 之前 cool 毫秒內有沒有平倉過。
func dcClosedRecently(trades []*PaperTrade, coin, dir, outcome string, at, cool int64) bool {
	for _, tr := range trades {
		if tr.Coin == coin && tr.Dir == dir && tr.Status == "closed" && tr.Outcome == outcome && tr.CloseTime != nil &&
			tr.CloseTime.UnixMilli() > at-cool && tr.CloseTime.UnixMilli() <= at {
			return true
		}
	}
	return false
}

func (s *Store) dcTick(r dcRunner) {
	b := r.b
	now := time.Now().UTC()
	coins := r.eng.due(now, func() []string { return donchianCoins(b) })
	st := &r.eng.st
	if r.eng.drop > 0 {
		log.Printf("⚠️ 策略[%s] 整點過了 10 分鐘還有 %d 個幣抓不到新的 1h K,這一小時放棄(這些幣這小時不會進場 / 不會用收盤出場)", b.name, r.eng.drop)
		st.Drop, r.eng.drop = r.eng.drop, 0
	}
	enabled := s.StrategyEnabled(b.strat()) && !r.retired
	st.Disabled = !s.StrategyEnabled(b.strat())
	st.Retired = r.retired
	st.Calls++
	defer s.dcSaveDiag(r)
	opened, closedN, loads := 0, 0, 0
	for _, coin := range coins {
		closed, forming, ok := s.dcBarsFor(r, coin, now, &loads)
		if !ok {
			continue
		}
		delete(r.eng.pend, coin)
		st.Done++
		// v7:有突破訊號才去抓散戶多空比(網路請求放在鎖外面)
		retailSkip, longAcct := false, 0.0
		if r.retail && enabled && !r.eng.boot {
			if dir, _, _, ok := dcSignal(closed, forming); ok {
				var shift float64
				retailSkip, shift, longAcct = s.dcRetailCheck(coin, dir, closed[len(closed)-1].Ts+dcBarMs)
				if retailSkip {
					log.Printf("策略[%s] %s %s 突破,散戶 24h 已往同方向擠 %.3f > %.2f,不進", b.name, coin, dir, shift, dcV7MaxRetailShift)
				}
			}
		}
		// v10:做多突破時看大盤(在鎖外面算)
		upSkip := false
		if r.upMax > 0 && enabled && !r.eng.boot {
			if dir, _, _, ok := dcSignal(closed, forming); ok && dir == "long" {
				up, upOK := s.dcUpPct(b.universe(), now)
				if upSkip = !upOK || up > r.upMax; upSkip {
					log.Printf("策略[%s] %s 做多突破,24h 上漲的幣 %.0f%%(上限 %.0f%%,資料足夠=%v),不進", b.name, coin, up, r.upMax, upOK)
				}
			}
		}
		var exits, entries, dirty []*PaperTrade
		func() {
			b.mu.Lock()
			defer b.mu.Unlock() // 中途出錯也要放鎖,不然 20 秒的盤中檢查會卡死
			var open *PaperTrade
			for _, tr := range b.trades {
				if tr.Coin == coin && tr.Status == "open" {
					open = tr
					break
				}
			}
			if open != nil {
				open.ATR = roundPx(dcATR(closed)) // 目前的 ATR(24),頁面顯示用
				open.ChanExit = dcChanLevelN(closed, open.Dir, r.exitN)
				if r.chandK > 0 {
					open.ChandExit = dcChandLevelK(open, closed, r.chandK)
				}
				gain, dd, peak := open.MaxGain, open.MaxDD, open.PeakMs
				px, outcome, at, upto, hit := dcExitScanP(open, closed, forming, r.exitN, r.chandK, r.lock)
				dcExcursion(open, closed[:upto]) // 最大獲利 / 回撤只算到出場那根
				if r.lock != nil {
					if r.atClose { // 只用已收 K 的最大獲利(盤中插針不算),跟 dcExitScanP / 回測一致
						open.LockExit = dcLockLevelS(open, dcClosedMFE(open, closed[:upto]), r.lock)
					} else {
						open.LockExit = dcLockLevelS(open, open.MaxGain, r.lock)
					}
				}
				if hit {
					closeTrade(open, px, outcome, at)
					exits = append(exits, open)
					open = nil
				} else if open.MaxGain != gain || open.MaxDD != dd || open.PeakMs != peak {
					dirty = append(dirty, open)
				}
			}
			if !enabled || r.eng.boot {
				return
			}
			sigFn := dcSignal
			if r.v3 {
				sigFn = dcSignalV3
			} else if r.v4 {
				sigFn = dcSignalV4
			} else if r.v5 {
				sigFn = dcSignalV5
			} else if r.v9 {
				sigFn = dcSignalV9
			}
			sig := closed[len(closed)-1]
			dir, entry, sl, ok := sigFn(closed, forming)
			if !ok {
				return
			}
			st.Sigs++
			switch {
			case open != nil:
				st.Held++
				return
			case (r.v3 && dcStoppedRecently(b.trades, coin, dir, sig.Ts+dcBarMs)) ||
				(r.lock != nil && dcClosedRecently(b.trades, coin, dir, "lock", sig.Ts+dcBarMs, dcLockCool)):
				st.Cool++
				return
			case retailSkip:
				st.Retail++
				return
			case upSkip:
				st.Market++
				return
			}
			if r.slCap > 0 && math.Abs(entry-sl)/entry*100 > r.slCap { // v6:停損最多離進場 slCap %
				if dir == "long" {
					sl = roundPx(entry * (1 - r.slCap/100))
				} else {
					sl = roundPx(entry * (1 + r.slCap/100))
				}
			}
			tr := &PaperTrade{ID: fmt.Sprintf("%s|%s|%d", b.name, coin, sig.Ts+dcBarMs), Coin: coin, Dir: dir,
				Entry: entry, SL: sl, Cur: entry, Status: "open", OpenTime: time.UnixMilli(sig.Ts + dcBarMs).UTC(),
				ATR: roundPx(dcATR(closed)), ChanExit: dcChanLevelN(closed, dir, r.exitN)}
			if r.chandK > 0 {
				tr.ChandExit = dcChandLevelK(tr, closed, r.chandK) // 還沒有進場後的收盤 → 0,下一小時才有
			}
			if r.retail {
				tr.LongAcct = longAcct // 進場當下散戶做多帳戶比例(CSV 的 long_acct)
			}
			b.trades = append(b.trades, tr)
			entries = append(entries, tr)
			st.Entered++
		}()
		if len(exits) > 0 {
			b.mu.Lock()
			microTrim(b)
			b.mu.Unlock()
		}
		for _, tr := range append(append(exits, entries...), dirty...) {
			if s.db != nil {
				s.db.upsertTrade(b.name, tr)
			}
		}
		for _, tr := range exits {
			s.notifyCloseBook(b.name, tr, now, false)
		}
		for _, tr := range entries {
			s.notifyOpenBook(b.name, tr)
		}
		opened += len(entries)
		closedN += len(exits)
		time.Sleep(25 * time.Millisecond)
	}
	if opened+closedN > 0 {
		log.Printf("策略[%s] 進場 %d 筆、出場 %d 筆", b.name, opened, closedN)
	}
}

// DCDiag 是唐奇安一本書「目前這一小時」的處理紀錄,顯示在策略頁上(查「為什麼 v2 有進、這本沒進」用)。
type DCDiag struct {
	Hour     int64  `json:"hour"`     // 哪一小時(這一小時開始的 ms;處理的是上一根收盤)
	Coins    int    `json:"coins"`    // 這小時要處理的幣數(幣池 + 持倉)
	Done     int    `json:"done"`     // 已處理(抓到新的一根 1h K)
	Drop     int    `json:"drop"`     // 整點過 10 分鐘還沒抓到、放棄的幣數
	Sigs     int    `json:"sigs"`     // 突破訊號數
	Entered  int    `json:"entered"`  // 進場
	Held     int    `json:"held"`     // 有訊號但這本已持有該幣
	Cool     int    `json:"cool"`     // 有訊號但在冷卻中
	Retail   int    `json:"retail"`   // 有訊號但散戶擠同邊(v7)
	Market   int    `json:"market"`   // 有做多訊號但大盤一起漲(v10)
	Boot     bool   `json:"boot"`     // 開機第一小時(只管持倉、不進場)
	Disabled bool   `json:"disabled"` // 進場開關關閉
	Retired  bool   `json:"retired"`  // 這個版本已停用(不再進場,持倉照常管理)
	Calls    int    `json:"calls"`    // 這小時跑了幾輪
	Err      string `json:"err,omitempty"`
	At       int64  `json:"at"` // 最後更新時間 ms
}

// dcSaveDiag 把這一小時的處理紀錄存到書上(頁面讀)。
func (s *Store) dcSaveDiag(r dcRunner) {
	d := r.eng.st
	d.At = time.Now().UnixMilli()
	r.b.mu.Lock()
	r.b.dcDiag = &d
	r.b.mu.Unlock()
}

// dcFetchLS 抓最近 300 筆(25 小時)5 分鐘的散戶多空帳戶比;測試會換掉它。
var dcFetchLS = func(s *Store, coin string) ([]exchange.LSPoint, error) {
	if s.ex == nil {
		return nil, fmt.Errorf("no exchange client")
	}
	return s.ex.BinanceLongShortHist(coin+"USDT", "5m", 300)
}

// dcRetailCheck(v7):at = 進場時間。skip = 散戶 24h 往 dir 方向擠超過門檻;抓不到資料 → 不擋(照常進場)。
func (s *Store) dcRetailCheck(coin, dir string, at int64) (skip bool, shift, longAcct float64) {
	pts, err := dcFetchLS(s, coin)
	if err != nil {
		return false, 0, 0
	}
	shift, longAcct, ok := dcRetailShift(pts, dir, at)
	return ok && shift > dcV7MaxRetailShift, shift, longAcct
}

// dcRetailShift:at 當下 vs 24 小時前的散戶 log(多/空) 變化,換成 dir 方向(正 = 散戶跟著擠到同一邊)。
// 兩個時間點各取「不晚於該時間、最多早 15 分鐘」的最後一筆;缺任何一筆 → ok=false。cur = at 當下做多帳戶比例。
func dcRetailShift(pts []exchange.LSPoint, dir string, at int64) (shift, cur float64, ok bool) {
	pick := func(t int64) (float64, bool) {
		var v float64
		found := false
		for _, p := range pts {
			if p.Ts <= t && p.Ts >= t-15*60_000 && p.LongAccount > 0 && p.LongAccount < 1 {
				v, found = p.LongAccount, true
			}
		}
		return v, found
	}
	now, ok1 := pick(at)
	prev, ok2 := pick(at - 24*dcBarMs)
	if !ok1 {
		return 0, 0, false
	}
	if !ok2 {
		return 0, now, false
	}
	lr := func(l float64) float64 { return math.Log(l / (1 - l)) }
	shift = lr(now) - lr(prev)
	if dir == "short" {
		shift = -shift
	}
	return shift, now, true
}

// dcSignal 看最新一根已收的 1h:收盤突破前 168 根的最高 / 最低 → 以下一根開盤進場,停損 = 進場 ∓ 3×ATR(24)。
func dcSignal(closed []exchange.Candle, forming *exchange.Candle) (dir string, entry, sl float64, ok bool) {
	return dcSignalN(closed, forming, dcEntryN)
}

// dcSignalN:同 dcSignal,進場通道用前 entryN 根。
func dcSignalN(closed []exchange.Candle, forming *exchange.Candle, entryN int) (dir string, entry, sl float64, ok bool) {
	n := len(closed)
	if n < entryN+1 || n < dcATRN+1 {
		return
	}
	sig := closed[n-1]
	hh, ll := closed[n-1-entryN].High, closed[n-1-entryN].Low
	for _, c := range closed[n-1-entryN : n-1] {
		hh, ll = max(hh, c.High), min(ll, c.Low)
	}
	switch {
	case sig.Close > hh:
		dir = "long"
	case sig.Close < ll:
		dir = "short"
	default:
		return
	}
	entry = sig.Close
	if forming != nil && forming.Ts == sig.Ts+dcBarMs && forming.Open > 0 {
		entry = forming.Open // 下一根開盤市價
	}
	atr := dcATR(closed)
	if atr <= 0 {
		return "", 0, 0, false
	}
	sl = entry - dcATRK*atr
	if dir == "short" {
		sl = entry + dcATRK*atr
	}
	return dir, roundPx(entry), roundPx(sl), true
}

// dcATR = 訊號那根(含)往前 24 根真實波幅的簡單平均。
func dcATR(closed []exchange.Candle) float64 {
	n := len(closed)
	if n < dcATRN+1 {
		return 0
	}
	sum := 0.0
	for i := n - dcATRN; i < n; i++ {
		c, pc := closed[i], closed[i-1].Close
		sum += max(c.High-c.Low, math.Abs(c.High-pc), math.Abs(c.Low-pc))
	}
	return sum / dcATRN
}

// dcExitScan 從進場那根開始一根一根重播:先看這根有沒有碰停損(跳空越過 → 開盤價),
// 再看這根收盤有沒有跌破 / 突破 12 根出場通道(→ 下一根開盤平倉)。回傳第一個出場事件。
// 出場時間記那根收盤的時刻(= 下一根開盤)。upto = 持倉期間的 K 到第幾根為止(closed[:upto])。
func dcExitScan(tr *PaperTrade, closed []exchange.Candle, forming *exchange.Candle) (px float64, outcome string, at time.Time, upto int, hit bool) {
	return dcExitScanV(tr, closed, forming, false)
}

// dcExitScanV:chand = true 時(唐奇安v2)每根收盤另外檢查吊燈停利(進場後最高 / 最低收盤 ∓ 3 × 那根的 ATR(24))。
func dcExitScanV(tr *PaperTrade, closed []exchange.Candle, forming *exchange.Candle, chand bool) (px float64, outcome string, at time.Time, upto int, hit bool) {
	k := 0.0
	if chand {
		k = dcATRK
	}
	return dcExitScanP(tr, closed, forming, dcExitN, k, nil)
}

// dcSignalV4:v2 的 168 根突破,再加兩個濾網 —— 突破 K 全距 ≤ 2.2 × 突破前 ATR(24),
// 突破前 24 根順向漲跌 ≤ 11%。
func dcSignalV4(closed []exchange.Candle, forming *exchange.Candle) (dir string, entry, sl float64, ok bool) {
	dir, entry, sl, ok = dcSignal(closed, forming)
	if !ok {
		return
	}
	n := len(closed)
	sig := closed[n-1]
	atr := dcATR(closed[:n-1])
	if n < 26 || atr <= 0 || sig.High-sig.Low > dcV4MaxBarATR*atr {
		return "", 0, 0, false
	}
	base := closed[n-25].Close
	if base <= 0 || pnl(dir, base, sig.Close) > dcV4MaxRunPct {
		return "", 0, 0, false
	}
	return
}

// dcSignalV9:v2 的 168 根突破,再要求突破前 168 根(不含突破那根)的最高 / 最低價差 ≤ 25%(盤整夠窄才做)。
func dcSignalV9(closed []exchange.Candle, forming *exchange.Candle) (dir string, entry, sl float64, ok bool) {
	dir, entry, sl, ok = dcSignal(closed, forming)
	if !ok {
		return
	}
	if w := dcChanWidthPct(closed, dcEntryN); w <= 0 || w > dcV9MaxWidthPct {
		return "", 0, 0, false
	}
	return
}

// dcChanWidthPct:最新一根已收 K 之前 n 根的(最高 / 最低 − 1)× 100。資料不足回 0。
func dcChanWidthPct(closed []exchange.Candle, n int) float64 {
	m := len(closed)
	if m < n+1 {
		return 0
	}
	hh, ll := closed[m-1-n].High, closed[m-1-n].Low
	for _, c := range closed[m-1-n : m-1] {
		hh, ll = max(hh, c.High), min(ll, c.Low)
	}
	if ll <= 0 {
		return 0
	}
	return (hh/ll - 1) * 100
}

// dcClosedMFE:進場後(含進場那根)已收 K 的最大有利 %(多:最高價;空:最低價)。
func dcClosedMFE(tr *PaperTrade, closed []exchange.Candle) float64 {
	from := tr.OpenTime.UnixMilli()
	m := 0.0
	for _, c := range closed {
		if c.Ts < from {
			continue
		}
		fav := c.High
		if tr.Dir == "short" {
			fav = c.Low
		}
		m = max(m, pnl(tr.Dir, tr.Entry, fav))
	}
	return m
}

// dcSignalV5:v2 的 168 根突破,再要求「突破 K 全距 ≤ 2.5 × 突破前 ATR(24)」或「突破前 72 根順向漲跌 ≥ 15%」。
func dcSignalV5(closed []exchange.Candle, forming *exchange.Candle) (dir string, entry, sl float64, ok bool) {
	dir, entry, sl, ok = dcSignal(closed, forming)
	if !ok {
		return
	}
	n := len(closed)
	if n < 74 {
		return "", 0, 0, false
	}
	sig := closed[n-1]
	if atr := dcATR(closed[:n-1]); atr > 0 && sig.High-sig.Low <= dcV5MaxBarATR*atr {
		return
	}
	if base := closed[n-73].Close; base > 0 && pnl(dir, base, sig.Close) >= dcV5MinRun72 {
		return
	}
	return "", 0, 0, false
}

// dcLockLevel:v4 / v5 的鎖利停損價(見 dcLockLevelS)。
func dcLockLevel(tr *PaperTrade, mfePct float64) float64 {
	return dcLockLevelS(tr, mfePct, dcV4Lock)
}

// dcLockLevelS:最大獲利 mfePct(%)依階梯 sc 對應的鎖利停損價(0 = 還沒啟動)。
func dcLockLevelS(tr *PaperTrade, mfePct float64, sc *dcLockSched) float64 {
	if sc == nil || tr.Entry <= 0 || tr.SL <= 0 || mfePct <= 0 {
		return 0
	}
	rPct := math.Abs(tr.Entry-tr.SL) / tr.Entry * 100
	lvl, ok := 0.0, false // 鎖在 +幾 %
	for _, st := range sc.R {
		if rPct > 0 && mfePct/rPct >= st.at {
			lvl, ok = max(lvl, st.keep*mfePct), true
		}
	}
	for _, st := range sc.Pct {
		if mfePct >= st.at {
			lvl, ok = max(lvl, st.keep*mfePct), true
		}
	}
	for _, st := range sc.Floor {
		if mfePct >= st.at {
			lvl, ok = max(lvl, st.keep), true
		}
	}
	if !ok {
		return 0
	}
	if tr.Dir == "long" {
		return roundPx(tr.Entry * (1 + lvl/100))
	}
	return roundPx(tr.Entry * (1 - lvl/100))
}

// dcExitScanP:出場通道用前 exitN 根;chandK > 0 時加吊燈停利(進場後最高 / 最低收盤 ∓ chandK × 那根的 ATR(24))。
// lock != nil 時(唐奇安v4 / v5 / v6)加漸進鎖利:每根收盤後依進場後最有利的盤中價更新鎖利停損,下一根盤中觸價就出(跳空用開盤價)。
// 收盤後新的鎖利線如果已經被還在走那根的開盤價越過,就以那個開盤價出場 —— 不能留給盤中檢查用鎖利價記帳(那個價已經成交不到)。
func dcExitScanP(tr *PaperTrade, closed []exchange.Candle, forming *exchange.Candle, exitN int, chandK float64, lock *dcLockSched) (px float64, outcome string, at time.Time, upto int, hit bool) {
	from := tr.OpenTime.UnixMilli()
	long := tr.Dir == "long"
	lockStop, mfe := 0.0, 0.0
	ext := 0.0 // 進場後(含這根)的最高收盤(多)/ 最低收盤(空)
	seen := false
	nextOpen := func(i int, c exchange.Candle) float64 {
		if i+1 < len(closed) {
			return closed[i+1].Open
		} else if forming != nil && forming.Ts == c.Ts+dcBarMs && forming.Open > 0 {
			return forming.Open
		}
		return c.Close
	}
	for i, c := range closed {
		if c.Ts < from {
			continue
		}
		end := time.UnixMilli(c.Ts + dcBarMs).UTC()
		if lockStop > 0 {
			if long && c.Low <= lockStop {
				return min(lockStop, c.Open), "lock", end, i + 1, true
			}
			if !long && c.High >= lockStop {
				return max(lockStop, c.Open), "lock", end, i + 1, true
			}
		}
		if tr.SL > 0 {
			if long && c.Low <= tr.SL {
				return min(tr.SL, c.Open), "sl", end, i + 1, true
			}
			if !long && c.High >= tr.SL {
				return max(tr.SL, c.Open), "sl", end, i + 1, true
			}
		}
		if !seen || (long && c.Close > ext) || (!long && c.Close < ext) {
			ext, seen = c.Close, true
		}
		if lock != nil {
			fav := c.High
			if !long {
				fav = c.Low
			}
			mfe = max(mfe, pnl(tr.Dir, tr.Entry, fav))
			if lv := dcLockLevelS(tr, mfe, lock); lv > 0 && (lockStop == 0 || (long && lv > lockStop) || (!long && lv < lockStop)) {
				lockStop = lv
			}
		}
		if i >= exitN {
			lo, hi := closed[i-exitN].Low, closed[i-exitN].High
			for _, p := range closed[i-exitN : i] {
				lo, hi = min(lo, p.Low), max(hi, p.High)
			}
			if (long && c.Close < lo) || (!long && c.Close > hi) {
				return nextOpen(i, c), "channel", end, i + 1, true
			}
		}
		if chandK > 0 {
			if atr := dcATR(closed[:i+1]); atr > 0 && ((long && c.Close < ext-chandK*atr) || (!long && c.Close > ext+chandK*atr)) {
				return nextOpen(i, c), "chandelier", end, i + 1, true
			}
		}
	}
	if n := len(closed); lockStop > 0 && forming != nil && forming.Open > 0 && forming.Ts == closed[n-1].Ts+dcBarMs &&
		((long && forming.Open <= lockStop) || (!long && forming.Open >= lockStop)) {
		return forming.Open, "lock", time.UnixMilli(forming.Ts).UTC(), n, true
	}
	return 0, "", time.Time{}, len(closed), false
}

// dcExcursion 用持倉期間的 K(含進場那根:進場在那根開盤)更新最大獲利 + 出現時間、最大回撤。
// 只會往更極端的方向調(重複跑、盤中即時價先更新過都沒關係)。
func dcExcursion(tr *PaperTrade, bars []exchange.Candle) {
	from := tr.OpenTime.UnixMilli()
	for _, c := range bars {
		if c.Ts < from {
			continue
		}
		fav, adv := c.High, c.Low
		if tr.Dir == "short" {
			fav, adv = c.Low, c.High
		}
		if g := r2(pnl(tr.Dir, tr.Entry, fav)); g > tr.MaxGain {
			tr.MaxGain, tr.PeakMs = g, c.Ts
		}
		if d := r2(pnl(tr.Dir, tr.Entry, adv)); d < tr.MaxDD {
			tr.MaxDD = d
		}
	}
}

// dcChanLevel 目前的通道出場價:多單 = 最近 12 根已收 K 的最低價、空單 = 最高價
// (下一根收盤破它 → 再下一根開盤平倉)。
func dcChanLevel(closed []exchange.Candle, dir string) float64 {
	return dcChanLevelN(closed, dir, dcExitN)
}

// dcChanLevelN:同 dcChanLevel,用最近 exitN 根。
func dcChanLevelN(closed []exchange.Candle, dir string, exitN int) float64 {
	n := len(closed)
	if n < exitN {
		return 0
	}
	lo, hi := closed[n-exitN].Low, closed[n-exitN].High
	for _, c := range closed[n-exitN:] {
		lo, hi = min(lo, c.Low), max(hi, c.High)
	}
	if dir == "short" {
		return roundPx(hi)
	}
	return roundPx(lo)
}

// dcChandLevel 目前的吊燈停利價:多單 = 進場後最高收盤 − 3 × 最新 ATR(24),空單 = 最低收盤 + 3 × ATR
// (下一根收盤破它 → 再下一根開盤平倉)。進場那根還沒收(沒有進場後的收盤)→ 0。
func dcChandLevel(tr *PaperTrade, closed []exchange.Candle) float64 {
	return dcChandLevelK(tr, closed, dcATRK)
}

// dcChandLevelK:同 dcChandLevel,吊燈停利用 k × ATR(24)。
func dcChandLevelK(tr *PaperTrade, closed []exchange.Candle, k float64) float64 {
	from := tr.OpenTime.UnixMilli()
	ext, seen := 0.0, false
	for _, c := range closed {
		if c.Ts < from {
			continue
		}
		if !seen || (tr.Dir == "long" && c.Close > ext) || (tr.Dir != "long" && c.Close < ext) {
			ext, seen = c.Close, true
		}
	}
	atr := dcATR(closed)
	if !seen || atr <= 0 {
		return 0
	}
	if tr.Dir == "long" {
		return roundPx(ext - k*atr)
	}
	return roundPx(ext + k*atr)
}

// DonchianMarkTick 每 20 秒:用即時價更新現價 / 最大獲利,碰到停損就出場(掛停損單的效果)。
func (s *Store) DonchianMarkTick() {
	now := time.Now().UTC()
	var px map[string]float64
	for _, r := range s.dcRunners() {
		if px == nil {
			px = s.livePrices()
		}
		s.dcMarkBookX(r.b, s.fillOpenPx(px, r.b), now, r.lock, r.atClose)
	}
}

// dcMark 用這組即時價(幣 → 價)更新唐奇安(v1)的持倉、出停損。
func (s *Store) dcMark(px map[string]float64, now time.Time) {
	s.dcMarkBook(s.donchianBook, px, now, nil)
}

// dcMarkBook:lock != nil(v4 / v5 / v6)時,用目前的最大獲利算鎖利停損,即時價碰到就以鎖利價出場。
func (s *Store) dcMarkBook(b *microBook, px map[string]float64, now time.Time, lock *dcLockSched) {
	s.dcMarkBookX(b, px, now, lock, false)
}

// dcMarkBookX:atClose = true(v8 / v9)時,鎖利 / 保護線用每小時收盤後算好的 tr.LockExit,
// 不跟著盤中即時價的最大獲利往上調(跟回測一致)。
func (s *Store) dcMarkBookX(b *microBook, px map[string]float64, now time.Time, lock *dcLockSched, atClose bool) {
	if len(px) == 0 {
		return
	}
	var closed []*PaperTrade
	b.mu.Lock()
	for _, tr := range b.trades {
		p := px[tr.Coin]
		if tr.Status != "open" || p <= 0 {
			continue
		}
		tr.Cur = roundPx(p)
		g := pnl(tr.Dir, tr.Entry, p)
		if r2(g) > tr.MaxGain {
			tr.MaxGain, tr.PeakMs = r2(g), now.UnixMilli()
		}
		if r2(g) < tr.MaxDD {
			tr.MaxDD = r2(g)
		}
		if lock != nil {
			lv := tr.LockExit
			if !atClose {
				lv = dcLockLevelS(tr, tr.MaxGain, lock)
			}
			if lv > 0 {
				tr.LockExit = lv
				if (tr.Dir == "long" && p <= lv) || (tr.Dir == "short" && p >= lv) {
					closeTrade(tr, lv, "lock", now)
					closed = append(closed, tr)
					continue
				}
			}
		}
		if tr.SL > 0 && ((tr.Dir == "long" && p <= tr.SL) || (tr.Dir == "short" && p >= tr.SL)) {
			closeTrade(tr, tr.SL, "sl", now)
			closed = append(closed, tr)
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
