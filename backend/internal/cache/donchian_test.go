package cache

import (
	"fmt"
	"math"
	"testing"
	"time"

	"datahunter/internal/exchange"
)

// flatBars 造 n 根 1h K(10 附近、全距 0.2),第一根從 start 開始。
func flatBars(start int64, n int) []exchange.Candle {
	cs := make([]exchange.Candle, n)
	for i := range cs {
		cs[i] = exchange.Candle{Ts: start + int64(i)*dcBarMs, Open: 10, High: 10.1, Low: 9.9, Close: 10, Volume: 100}
	}
	return cs
}

func TestDonchianSignal(t *testing.T) {
	cs := flatBars(0, 180)
	sig := &cs[len(cs)-1]
	sig.High, sig.Close = 11, 11 // 收盤 > 前 168 根最高 10.1
	forming := &exchange.Candle{Ts: sig.Ts + dcBarMs, Open: 11.2}
	dir, entry, sl, ok := dcSignal(cs, forming)
	atr := (23*0.2 + 1.1) / 24 // 訊號那根 TR = 高 11 − 低 9.9
	if !ok || dir != "long" || entry != 11.2 || math.Abs(sl-(11.2-3*atr)) > 0.01 {
		t.Fatalf("long breakout: %v %v %v %v (atr %.4f)", dir, entry, sl, ok, atr)
	}
	sig.High, sig.Close = 10.1, 10.1 // 只碰到、沒有收在上面 → 不算
	if _, _, _, ok := dcSignal(cs, forming); ok {
		t.Fatal("close must be strictly above the 168-bar high")
	}
	sig.High, sig.Low, sig.Close = 10, 9, 9.5 // 收盤 < 前 168 根最低 9.9 → 做空
	dir, _, sl, ok = dcSignal(cs, forming)
	if !ok || dir != "short" || sl <= 11.2 {
		t.Fatalf("short breakout: %v %v %v", dir, sl, ok)
	}
	// 盤中突破但收回 → 不算(只看收盤)
	sig.High, sig.Low, sig.Close = 12, 9.95, 10
	if _, _, _, ok := dcSignal(cs, forming); ok {
		t.Fatal("intrabar spike that closes back inside is not a signal")
	}
	if _, _, _, ok := dcSignal(cs[:168], forming); ok {
		t.Fatal("needs 168 prior bars")
	}
}

func TestDonchianExitScan(t *testing.T) {
	cs := flatBars(0, 40)
	tr := &PaperTrade{Dir: "long", Entry: 10, SL: 9, Status: "open", OpenTime: time.UnixMilli(cs[20].Ts)}
	if _, _, _, upto, hit := dcExitScan(tr, cs, nil); hit || upto != 40 {
		t.Fatal("flat market: no exit")
	}
	// 通道出場:第 30 根收盤 < 前 12 根最低 9.9 → 第 31 根開盤平倉
	cs[30].Low, cs[30].Close = 9.5, 9.8
	cs[31].Open = 9.7
	px, outcome, at, upto, hit := dcExitScan(tr, cs, nil)
	if !hit || outcome != "channel" || px != 9.7 || at.UnixMilli() != cs[31].Ts || upto != 31 {
		t.Fatalf("channel exit: %v %v %v %v", px, outcome, at, hit)
	}
	// 同一根先碰停損 → 停損優先(盤中觸價)
	cs[30].Low = 8.9
	px, outcome, _, _, hit = dcExitScan(tr, cs, nil)
	if !hit || outcome != "sl" || px != 9 {
		t.Fatalf("stop first: %v %v", px, outcome)
	}
	// 跳空越過停損 → 開盤價成交
	cs[30].Open = 8.5
	if px, _, _, _, _ := dcExitScan(tr, cs, nil); px != 8.5 {
		t.Fatalf("gap through stop fills at open, got %v", px)
	}
	// 最新一根才觸發通道出場 → 用還在走那根的開盤
	cs2 := flatBars(0, 40)
	cs2[39].Low, cs2[39].Close = 9.5, 9.8
	px, outcome, _, _, hit = dcExitScan(tr, cs2, &exchange.Candle{Ts: cs2[39].Ts + dcBarMs, Open: 9.75})
	if !hit || outcome != "channel" || px != 9.75 {
		t.Fatalf("exit at forming open: %v %v", px, outcome)
	}
	// 空單:收盤 > 前 12 根最高 → 出場
	sh := &PaperTrade{Dir: "short", Entry: 10, SL: 11, Status: "open", OpenTime: time.UnixMilli(cs2[20].Ts)}
	cs3 := flatBars(0, 40)
	cs3[35].High, cs3[35].Close = 10.4, 10.3
	if _, outcome, _, _, hit := dcExitScan(sh, cs3, nil); !hit || outcome != "channel" {
		t.Fatal("short channel exit")
	}
}

// dcStore 把 coin 的 1h K(結尾是「這個小時還在走的那根」)放進快取。
func dcStore(t *testing.T, coin string, mod func(cs []exchange.Candle)) (*Store, []exchange.Candle) {
	t.Helper()
	s := &Store{candleCache: newTTLCache(time.Hour), coins: []string{coin},
		symTypes: map[string]string{}, symTime: time.Now()}
	cur := time.Now().UnixMilli() / dcBarMs * dcBarMs
	cs := flatBars(cur-int64(dcKlines-1)*dcBarMs, dcKlines)
	mod(cs)
	s.candleCache.get(fmt.Sprintf("%s|1h|%d", coin, dcKlines), func() (any, error) { return cs, nil })
	s.donchianBook = s.newDonchianBook()
	s.dcEng = &hourEngine{}
	return s, cs
}

func TestDonchianTick(t *testing.T) {
	s, cs := dcStore(t, "AAA", func(cs []exchange.Candle) {
		sig := &cs[len(cs)-2]
		sig.High, sig.Close = 11, 11
		cs[len(cs)-1].Open = 11.1
	})
	b := s.donchianBook
	s.DonchianTick() // 開機第一輪:只管持倉、不進場
	if len(b.trades) != 0 {
		t.Fatal("boot pass must not open")
	}
	s.dcEng.bucket = 0 // 模擬下一個小時
	s.DonchianTick()
	if len(b.trades) != 1 {
		t.Fatalf("should open on breakout, got %d", len(b.trades))
	}
	tr := b.trades[0]
	if tr.Dir != "long" || tr.Entry != 11.1 || tr.SL >= 11.1 || tr.OpenTime.UnixMilli() != cs[len(cs)-1].Ts {
		t.Fatalf("bad trade: %+v", tr)
	}
	if want := roundPx((23*0.2 + 1.1) / 24); tr.ATR != want {
		t.Fatalf("entry ATR = %v, want %v", tr.ATR, want)
	}
	tr.ATR = 0
	s.dcEng.bucket = 0
	s.DonchianTick() // 持倉中:每小時更新目前的 ATR
	if tr.ATR == 0 {
		t.Fatal("open position should get the current ATR each hour")
	}
	s.dcEng.bucket = 0
	s.DonchianTick() // 同一根已持有 → 不加碼
	if len(b.trades) != 1 {
		t.Fatal("no pyramiding")
	}
	// 停用:不進新單,但持倉照樣管
	tr.Status = "closed"
	s.stratOff = map[string]bool{"donchian": true}
	s.dcEng.bucket = 0
	s.DonchianTick()
	if len(b.trades) != 1 {
		t.Fatal("disabled: no new entries")
	}
}

func TestDonchianReverse(t *testing.T) {
	// 空單持倉中,最新一根收盤同時突破 12 根出場通道與 168 根進場通道 → 平空、同一根反手做多
	s, cs := dcStore(t, "AAA", func(cs []exchange.Candle) {
		sig := &cs[len(cs)-2]
		sig.High, sig.Close = 11, 11
		cs[len(cs)-1].Open = 11.1
	})
	b := s.donchianBook
	b.trades = []*PaperTrade{{ID: "x", Coin: "AAA", Dir: "short", Entry: 10, SL: 12, Status: "open",
		OpenTime: time.UnixMilli(cs[len(cs)-30].Ts)}}
	s.dcEng.seeded = true
	s.DonchianTick()
	if len(b.trades) != 2 {
		t.Fatalf("should close short and open long, got %d trades", len(b.trades))
	}
	var short, long *PaperTrade
	for _, tr := range b.trades {
		if tr.Dir == "short" {
			short = tr
		} else {
			long = tr
		}
	}
	if short.Status != "closed" || short.Outcome != "channel" || short.Cur != 11.1 || long == nil || long.Status != "open" {
		t.Fatalf("reverse: short %+v long %+v", short, long)
	}
}

func TestDonchianMarkStop(t *testing.T) {
	s, _ := dcStore(t, "AAA", func([]exchange.Candle) {})
	b := s.donchianBook
	b.trades = []*PaperTrade{{ID: "x", Coin: "AAA", Dir: "long", Entry: 10, SL: 9, Status: "open", OpenTime: time.Now()}}
	s.dcMark(map[string]float64{"AAA": 9.4}, time.Now())
	if tr := b.trades[0]; tr.Status != "open" || tr.Cur != 9.4 {
		t.Fatalf("above stop: stays open with live price: %+v", tr)
	}
	s.dcMark(map[string]float64{"AAA": 8.9}, time.Now())
	if tr := b.trades[0]; tr.Status != "closed" || tr.Outcome != "sl" || tr.Cur != 9 {
		t.Fatalf("live stop should fill at the stop price: %+v", tr)
	}
}

func TestDonchianExcursion(t *testing.T) {
	cs := flatBars(0, 10)
	tr := &PaperTrade{Dir: "long", Entry: 10, SL: 9, OpenTime: time.UnixMilli(cs[3].Ts)}
	cs[2].High, cs[2].Low = 20, 1 // 進場前:不算
	cs[3].Low = 9.5               // 進場那根(在開盤進場):算 → −5%
	cs[6].High = 11.2             // 高點在第 7 根 → +12%
	cs[8].High = 11.2             // 一樣高:時間不改成較晚那根
	dcExcursion(tr, cs)
	if tr.MaxGain != 12 || tr.PeakMs != cs[6].Ts || tr.MaxDD != -5 {
		t.Fatalf("long excursion: gain %v at %v, dd %v", tr.MaxGain, tr.PeakMs, tr.MaxDD)
	}
	sh := &PaperTrade{Dir: "short", Entry: 10, SL: 11, OpenTime: time.UnixMilli(cs[3].Ts)}
	cs2 := flatBars(0, 10)
	cs2[5].Low, cs2[7].High = 9, 10.4 // 空單:低點有利 +10%、高點不利 −4%
	dcExcursion(sh, cs2)
	if sh.MaxGain != 10 || sh.PeakMs != cs2[5].Ts || sh.MaxDD != -4 {
		t.Fatalf("short excursion: gain %v at %v, dd %v", sh.MaxGain, sh.PeakMs, sh.MaxDD)
	}
}

func TestDonchianChanLevel(t *testing.T) {
	cs := flatBars(0, 30)
	cs[20].Low, cs[25].High = 9.2, 10.9
	cs[10].Low = 5 // 超過 12 根前:不算
	if lv := dcChanLevel(cs, "long"); lv != 9.2 {
		t.Fatalf("long channel exit = %v, want 9.2", lv)
	}
	if lv := dcChanLevel(cs, "short"); lv != 10.9 {
		t.Fatalf("short channel exit = %v, want 10.9", lv)
	}
	// 跟出場規則一致:下一根收盤 < 這個價 → dcExitScan 判通道出場
	tr := &PaperTrade{Dir: "long", Entry: 10, SL: 8, Status: "open", OpenTime: time.UnixMilli(cs[15].Ts)}
	next := append(append([]exchange.Candle{}, cs...), exchange.Candle{Ts: cs[29].Ts + dcBarMs, Open: 9.5, High: 9.5, Low: 9.1, Close: 9.15})
	if _, outcome, _, _, hit := dcExitScan(tr, next, nil); !hit || outcome != "channel" {
		t.Fatal("closing below the shown channel level must trigger the channel exit")
	}
}

func TestDonchianTickRecordsExcursion(t *testing.T) {
	s, cs := dcStore(t, "AAA", func(cs []exchange.Candle) {
		n := len(cs)
		cs[n-5].Low = 9.6   // 進場後跌到 −4%
		cs[n-3].High = 10.8 // 進場後最高 +8%
	})
	b := s.donchianBook
	tr := &PaperTrade{ID: "x", Coin: "AAA", Dir: "long", Entry: 10, SL: 9, Status: "open", OpenTime: time.UnixMilli(cs[len(cs)-8].Ts)}
	b.trades = []*PaperTrade{tr}
	s.dcEng.seeded = true
	s.DonchianTick()
	if tr.Status != "open" || tr.MaxDD != -4 || tr.MaxGain != 8 || tr.PeakMs != cs[len(cs)-3].Ts || tr.ChanExit != 9.6 || tr.ATR == 0 {
		t.Fatalf("tick should record excursion / channel exit: %+v", tr)
	}
	// 盤中即時價創新高 → 時間記現在;跌更深 → 回撤更新
	now := time.Now()
	s.dcMark(map[string]float64{"AAA": 11}, now)
	if tr.MaxGain != 10 || tr.PeakMs != now.UnixMilli() {
		t.Fatalf("live new high: %+v", tr)
	}
	s.dcMark(map[string]float64{"AAA": 9.5}, now)
	if tr.MaxDD != -5 || tr.Status != "open" {
		t.Fatalf("live drawdown: %+v", tr)
	}
}

// trendBars:前 20 根平盤在 10,第 20~30 根收盤每根 +0.3 漲到 13,之後平盤在 13(K 線全距 ±0.1、開盤 = 前一根收盤)。
func trendBars(n int) []exchange.Candle {
	cs := make([]exchange.Candle, n)
	px := 10.0
	for i := range cs {
		o := px
		if i >= 20 && i <= 30 {
			px = 10 + float64(i-20)*0.3
		}
		cs[i] = exchange.Candle{Ts: int64(i) * dcBarMs, Open: o, High: math.Max(o, px) + 0.1, Low: math.Min(o, px) - 0.1, Close: px, Volume: 100}
	}
	return cs
}

func TestDonchianChandelier(t *testing.T) {
	tr := &PaperTrade{Dir: "long", Entry: 10, SL: 8, Status: "open", OpenTime: time.UnixMilli(20 * dcBarMs)}
	cs := trendBars(40)
	if _, _, _, _, hit := dcExitScanV(tr, cs, nil, true); hit {
		t.Fatal("holding near the high: no chandelier exit")
	}
	lv := dcChandLevel(tr, cs)
	if want := roundPx(13 - dcATRK*dcATR(cs)); lv != want || lv <= 10 {
		t.Fatalf("chandelier level %v, want %v (above entry = locked profit)", lv, want)
	}
	// 第 36 根收盤跌到最高收盤 − 3 ATR 之下(但還在 12 根通道內)→ 第 37 根開盤出場,記 chandelier
	cs[36].Close, cs[36].Low = 11.5, 11.4
	cs[37].Open = 11.45
	px, outcome, at, upto, hit := dcExitScanV(tr, cs, nil, true)
	if !hit || outcome != "chandelier" || px != 11.45 || at.UnixMilli() != cs[37].Ts || upto != 37 {
		t.Fatalf("chandelier exit: %v %v %v %v %v", px, outcome, at, upto, hit)
	}
	if lo := dcChanLevel(cs[:36], "long"); cs[36].Close < lo {
		t.Fatalf("test setup: should still be inside the 12-bar channel (%v vs %v)", cs[36].Close, lo)
	}
	// v1(沒有吊燈停利)同一段走勢不出場
	if _, _, _, _, hit := dcExitScanV(tr, cs, nil, false); hit {
		t.Fatal("v1 has no chandelier exit")
	}
	// 只看收盤:盤中低點跌破、收盤收回 → 不出場
	cs2 := trendBars(40)
	cs2[36].Low = 11
	if _, _, _, _, hit := dcExitScanV(tr, cs2, nil, true); hit {
		t.Fatal("intrabar wick below the line must not trigger (close-based)")
	}
	// 同一根也跌破 12 根通道 → 記 channel
	cs3 := trendBars(40)
	cs3[34].Close, cs3[34].Low = 9.5, 9.4
	if _, outcome, _, _, hit := dcExitScanV(tr, cs3, nil, true); !hit || outcome != "channel" {
		t.Fatalf("both on the same bar → channel, got %v", outcome)
	}
	// 初始停損照樣優先(盤中觸價)
	cs4 := trendBars(40)
	cs4[25].Low = 7.9
	if _, outcome, _, _, hit := dcExitScanV(tr, cs4, nil, true); !hit || outcome != "sl" {
		t.Fatalf("initial stop still first, got %v", outcome)
	}
}

func TestDonchianChandelierShort(t *testing.T) {
	// 鏡像:價格上下翻轉(20 − 價)
	cs := trendBars(40)
	for i := range cs {
		c := &cs[i]
		c.Open, c.Close, c.High, c.Low = 20-c.Open, 20-c.Close, 20-c.Low, 20-c.High
	}
	tr := &PaperTrade{Dir: "short", Entry: 10, SL: 12, Status: "open", OpenTime: time.UnixMilli(20 * dcBarMs)}
	if lv := dcChandLevel(tr, cs); lv != roundPx(7+dcATRK*dcATR(cs)) {
		t.Fatalf("short level = %v", lv)
	}
	cs[36].Close, cs[36].High = 8.5, 8.6
	if _, outcome, _, _, hit := dcExitScanV(tr, cs, nil, true); !hit || outcome != "chandelier" {
		t.Fatalf("short chandelier exit, got %v", outcome)
	}
}

func TestDonchianV2Tick(t *testing.T) {
	s, cs := dcStore(t, "AAA", func(cs []exchange.Candle) {
		sig := &cs[len(cs)-2]
		sig.High, sig.Close = 11, 11
		cs[len(cs)-1].Open = 11.1
	})
	s.donchianV2Book = s.newDonchianV2Book()
	s.dcEng2 = &hourEngine{seeded: true}
	s.dcEng.seeded = true
	s.DonchianTick()
	v1, v2 := s.donchianBook.trades, s.donchianV2Book.trades
	if len(v1) != 1 || len(v2) != 1 {
		t.Fatalf("both books enter on the same breakout: v1 %d v2 %d", len(v1), len(v2))
	}
	if want := fmt.Sprintf("donchianv2|AAA|%d", cs[len(cs)-1].Ts); v2[0].ID != want || v2[0].Entry != 11.1 || v2[0].ChanExit == 0 {
		t.Fatalf("v2 trade: %+v", v2[0])
	}
	if v1[0].ChandExit != 0 {
		t.Fatal("v1 has no chandelier level")
	}
	// 持倉中:吊燈停利價 = 進場後最高收盤 − 3 × 最新 ATR
	tr := v2[0]
	tr.OpenTime, tr.SL = time.UnixMilli(cs[len(cs)-3].Ts), 5 // 往前挪:進場後收盤 10 → 11
	s.dcEng2.bucket = 0
	s.DonchianTick()
	if tr.Status != "open" || tr.ChandExit != roundPx(11-dcATRK*dcATR(cs[:len(cs)-1])) {
		t.Fatalf("v2 chandelier level: %+v", tr)
	}
}

// v3Series:共 total 根(最後一根 = 還在走的那根),前面振幅 ±wide、最後 narrowN 根(含)振幅 ±0.5,
// 最新一根已收的 K 收盤 brk(突破)。Ts 從 start 開始。
func v3Series(start int64, total, narrowN int, wide, brk float64) []exchange.Candle {
	cs := make([]exchange.Candle, total)
	for i := range cs {
		a := wide
		if i >= total-1-narrowN {
			a = 0.5
		}
		cs[i] = exchange.Candle{Ts: start + int64(i)*dcBarMs, Open: 100, High: 100 + a, Low: 100 - a, Close: 100, Volume: 100}
	}
	sig := &cs[total-2]
	sig.Close, sig.High = brk, brk+0.1
	cs[total-1].Open = brk
	return cs
}

func TestDonchianV3Width(t *testing.T) {
	cs := v3Series(0, 2400, 400, 5, 102)
	closed := cs[:len(cs)-1]
	w, med, ok := dcV3Width(closed)
	if !ok || math.Abs(w-0.01) > 1e-9 || math.Abs(med-0.10) > 1e-9 {
		t.Fatalf("narrow channel before breakout: w=%v med=%v ok=%v", w, med, ok)
	}
	if dir, entry, sl, ok := dcSignalV3(closed, &cs[len(cs)-1]); !ok || dir != "long" || entry != 102 || sl >= entry {
		t.Fatalf("narrow + breakout → long: %v %v %v %v", dir, entry, sl, ok)
	}
	// 通道沒有比平常窄(全部 ±5)→ 突破也不進
	cs2 := v3Series(0, 2400, 0, 5, 106)
	if _, _, _, ok := dcSignalV3(cs2[:len(cs2)-1], &cs2[len(cs2)-1]); ok {
		t.Fatal("channel not narrower than the 2000-bar median → no entry")
	}
	if _, _, _, ok := dcSignal(cs2[:len(cs2)-1], &cs2[len(cs2)-1]); !ok {
		t.Fatal("test setup: it is a 168-bar breakout")
	}
	// 歷史不夠 2000 根寬度 → 不進
	if _, _, ok := dcV3Width(closed[len(closed)-2000:]); ok {
		t.Fatal("needs 336 + 2000 bars")
	}
	// 突破的是 336 根:只破 168 根、沒破 336 根 → 不進
	cs3 := v3Series(0, 2400, 400, 5, 102)
	cs3[len(cs3)-300].High = 103
	if _, _, _, ok := dcSignalV3(cs3[:len(cs3)-1], &cs3[len(cs3)-1]); ok {
		t.Fatal("must break the 336-bar high")
	}
}

func TestDonchianV3StopCooldown(t *testing.T) {
	at := int64(1000) * dcBarMs
	mk := func(dir, outcome string, hoursAgo int64) *PaperTrade {
		return &PaperTrade{Coin: "AAA", Dir: dir, Status: "closed", Outcome: outcome, CloseTime: tptr(time.UnixMilli(at - hoursAgo*dcBarMs))}
	}
	cases := []struct {
		name string
		tr   *PaperTrade
		want bool
	}{
		{"同方向 10h 前停損", mk("long", "sl", 10), true},
		{"同方向 47h 前停損", mk("long", "sl", 47), true},
		{"同方向 49h 前停損", mk("long", "sl", 49), false},
		{"反方向停損", mk("short", "sl", 10), false},
		{"吊燈停利出場不算", mk("long", "chandelier", 10), false},
		{"通道出場不算", mk("long", "channel", 10), false},
		{"沒有平倉時間", &PaperTrade{Coin: "AAA", Dir: "long", Status: "closed", Outcome: "sl"}, false},
	}
	for _, c := range cases {
		if got := dcStoppedRecently([]*PaperTrade{c.tr}, "AAA", "long", at); got != c.want {
			t.Fatalf("%s: got %v", c.name, got)
		}
	}
}

func TestDonchianV3Exit(t *testing.T) {
	// 跌到 3 ATR 以下、但還在 4 ATR 以內 → v2 會出、v3 不出
	tr := &PaperTrade{Dir: "long", Entry: 10, SL: 8, Status: "open", OpenTime: time.UnixMilli(20 * dcBarMs)}
	cs := trendBars(40)
	cs[36].Close, cs[36].Low = 11.7, 11.6
	atr := dcATR(cs[:37])
	if !(11.7 < 13-3*atr && 11.7 > 13-4*atr) {
		t.Fatalf("test setup: atr %v", atr)
	}
	if _, outcome, _, _, hit := dcExitScanP(tr, cs, nil, dcExitN, dcATRK, nil); !hit || outcome != "chandelier" {
		t.Fatal("3×ATR should exit")
	}
	if _, _, _, _, hit := dcExitScanP(tr, cs, nil, dcV3ExitN, dcV3ChandK, nil); hit {
		t.Fatal("4×ATR should hold")
	}
	// 24 根通道:跌破 12 根低點但沒破 24 根低點 → v3 不出
	cs2 := trendBars(60)
	cs2[50].Close, cs2[50].Low = 12.9, 12.85
	for i := 40; i < 50; i++ {
		cs2[i].Low = 12.95
	}
	if lv12, lv24 := dcChanLevelN(cs2[:50], "long", 12), dcChanLevelN(cs2[:50], "long", 24); lv24 >= lv12 {
		t.Fatalf("24-bar channel is wider: %v vs %v", lv24, lv12)
	}
}

// tickUnretired 跑一輪但不看「已停用」:已停用版本的進場規則還是要測得到。
func tickUnretired(s *Store) {
	for _, r := range s.dcRunners() {
		r.retired = false
		s.dcTick(r)
	}
}

func TestDonchianV3Tick(t *testing.T) {
	cur := time.Now().UnixMilli() / dcBarMs * dcBarMs
	all := v3Series(cur-2399*dcBarMs, 2400, 400, 5, 102)
	s, _ := dcStore(t, "AAA", func(cs []exchange.Candle) { copy(cs, all[2400-dcKlines:]) })
	s.donchianV3Book = s.newDonchianV3Book()
	s.dcEng3 = &hourEngine{seeded: true}
	s.dcEng.seeded = true
	s.dcV3Hist = map[string][]exchange.Candle{"AAA": append([]exchange.Candle(nil), all[:2300]...)}
	b := s.donchianV3Book
	// 同方向 10 小時前剛被停損 → 不進
	b.trades = []*PaperTrade{{ID: "old", Coin: "AAA", Dir: "long", Status: "closed", Outcome: "sl", CloseTime: tptr(time.UnixMilli(cur - 10*dcBarMs))}}
	tickUnretired(s)
	if len(b.trades) != 1 {
		t.Fatalf("48h stop cooldown should block, got %d trades", len(b.trades))
	}
	if h := s.dcV3Hist["AAA"]; len(h) != 2399 || h[len(h)-1].Ts != cur-dcBarMs {
		t.Fatalf("history should be stitched up to the last closed bar: %d", len(h))
	}
	b.trades = nil
	s.dcEng3.bucket = 0
	tickUnretired(s)
	if len(b.trades) != 1 {
		t.Fatalf("v3 should enter, got %d", len(b.trades))
	}
	tr := b.trades[0]
	if tr.ID != fmt.Sprintf("donchianv3|AAA|%d", cur) || tr.Dir != "long" || tr.Entry != 102 || tr.ChanExit != dcChanLevelN(all[:2399], "long", 24) {
		t.Fatalf("v3 trade: %+v", tr)
	}
	// 歷史接不上又抓不到(沒有交易所)、也沒持倉 → 這一輪跳過
	s.dcV3Hist = map[string][]exchange.Candle{}
	b.trades = nil
	s.dcEng3.bucket = 0
	tickUnretired(s)
	if len(b.trades) != 0 || !s.dcEng3.pend["AAA"] {
		t.Fatal("no history → retry next minute, no entry")
	}
}

func tptr(t time.Time) *time.Time { return &t }

func TestDonchianV4Filter(t *testing.T) {
	// 平盤 10 附近(全距 0.2,ATR ≈ 0.2),最後一根收盤突破 168 根高點
	mk := func(sigHigh, sigLow, sigClose, base float64) []exchange.Candle {
		cs := flatBars(0, 200)
		cs[len(cs)-25].Close = base // 突破那根往前 24 根的收盤(漲跌幅基準)
		s := &cs[len(cs)-1]
		s.High, s.Low, s.Close = sigHigh, sigLow, sigClose
		return cs
	}
	// 正常大小的突破:全距 0.4 ≈ 2×ATR → 進
	if dir, _, _, ok := dcSignalV4(mk(10.35, 9.95, 10.3, 10), nil); !ok || dir != "long" {
		t.Fatal("normal breakout should pass")
	}
	// 一根暴拉 K:全距 1.0 ≈ 5×ATR → v2 會進、v4 不進
	if _, _, _, ok := dcSignal(mk(11, 10, 10.9, 10), nil); !ok {
		t.Fatal("test setup: v2 breakout")
	}
	if _, _, _, ok := dcSignalV4(mk(11, 10, 10.9, 10), nil); ok {
		t.Fatal("bar range > 2.2×ATR should be filtered")
	}
	// 突破前 24 根已經漲了 15%(基準 9 → 10.3)→ 不進
	if _, _, _, ok := dcSignalV4(mk(10.35, 9.95, 10.3, 9), nil); ok {
		t.Fatal("prior 24h run > 11% should be filtered")
	}
}

func TestDonchianLockLevel(t *testing.T) {
	tr := &PaperTrade{Dir: "long", Entry: 100, SL: 95} // R = 5%
	cases := []struct{ mfe, want float64 }{
		{9, 0},     // 還不到 2R(10%)
		{10, 103},  // 2R → 鎖 30% → +3%
		{20, 108},  // +15% → 鎖 40% → +8%
		{40, 124},  // +30% → 60%
		{60, 145},  // +50% → 75%
		{100, 180}, // +80% → 80%
	}
	for _, c := range cases {
		if got := dcLockLevel(tr, c.mfe); math.Abs(got-c.want) > 1e-9 {
			t.Fatalf("long mfe %v%%: lock %v, want %v", c.mfe, got, c.want)
		}
	}
	sh := &PaperTrade{Dir: "short", Entry: 100, SL: 110} // R = 10%:2R = 20%,但 +15% 那階先到
	if got := dcLockLevel(sh, 16); math.Abs(got-93.6) > 1e-9 {
		t.Fatalf("short mfe 16%%: lock %v, want 93.6", got)
	}
}

func TestDonchianV4LockExit(t *testing.T) {
	tr := &PaperTrade{Dir: "long", Entry: 10, SL: 9.5, Status: "open", OpenTime: time.UnixMilli(20 * dcBarMs)}
	cs := flatBars(0, 40)
	for i := 20; i < 40; i++ {
		cs[i].Open, cs[i].High, cs[i].Low, cs[i].Close = 10.5, 10.6, 10.4, 10.5
	}
	cs[25].High = 12.2 // 最高 +22% → 鎖 40% → 停損 10.88(下一根開始生效)
	cs[25].Low = 10.4
	if _, _, _, _, hit := dcExitScanP(tr, cs, nil, dcExitN, dcATRK, nil); hit {
		t.Fatal("without lock: stays open")
	}
	px, outcome, at, _, hit := dcExitScanP(tr, cs, nil, dcExitN, dcATRK, dcV4Lock)
	if !hit || outcome != "lock" || at.UnixMilli() != cs[26].Ts+dcBarMs || math.Abs(px-10.5) > 1e-9 {
		// 第 26 根開盤 10.5 已經在鎖利價 10.88 之下 → 用開盤價成交
		t.Fatalf("lock exit: px=%v outcome=%v at=%v hit=%v", px, outcome, at, hit)
	}
	// 盤中:即時價跌破鎖利價 → 以鎖利價出場
	s, _ := dcStore(t, "AAA", func([]exchange.Candle) {})
	s.donchianV4Book = s.newDonchianV4Book()
	b := s.donchianV4Book
	live := &PaperTrade{ID: "x", Coin: "AAA", Dir: "long", Entry: 10, SL: 9.5, Status: "open", OpenTime: time.Now()}
	b.trades = []*PaperTrade{live}
	s.dcMarkBook(b, map[string]float64{"AAA": 12}, time.Now(), dcV4Lock) // +20%
	if live.Status != "open" || live.LockExit != 10.8 {
		t.Fatalf("lock level after +20%%: %+v", live)
	}
	s.dcMarkBook(b, map[string]float64{"AAA": 10.7}, time.Now(), dcV4Lock)
	if live.Status != "closed" || live.Outcome != "lock" || live.Cur != 10.8 {
		t.Fatalf("live lock exit: %+v", live)
	}
}

func TestDonchianV5Filter(t *testing.T) {
	// 平盤 10(ATR ≈ 0.2),最後一根收盤突破 168 根高點
	mk := func(sigHigh, sigLow, sigClose, base72 float64) []exchange.Candle {
		cs := flatBars(0, 200)
		cs[len(cs)-73].Close = base72 // 突破那根往前 72 根的收盤(漲跌幅基準)
		s := &cs[len(cs)-1]
		s.High, s.Low, s.Close = sigHigh, sigLow, sigClose
		return cs
	}
	// ① 緩漲型:突破 K 小(≈2×ATR)→ 進(72h 漲幅多少都沒關係)
	if _, _, _, ok := dcSignalV5(mk(10.35, 9.95, 10.3, 10), nil); !ok {
		t.Fatal("small breakout bar should pass")
	}
	// 暴拉 K(≈5×ATR)、之前 72h 沒怎麼動 → 不進(v2 會進)
	if _, _, _, ok := dcSignal(mk(11, 10, 10.9, 10), nil); !ok {
		t.Fatal("test setup: v2 breakout")
	}
	if _, _, _, ok := dcSignalV5(mk(11, 10, 10.9, 10), nil); ok {
		t.Fatal("big bar without a prior run should be filtered")
	}
	// ② 暴拉 K,但 72h 前收盤 9 → 現在 10.9(+21%)= 已經在走的強勢幣 → 進
	if _, _, _, ok := dcSignalV5(mk(11, 10, 10.9, 9), nil); !ok {
		t.Fatal("big bar after a ≥15% 72h run should pass")
	}
}

func TestDonchianV5Tick(t *testing.T) {
	// v5 已停用(2026-12-04):有訊號也不進場,但既有持倉的鎖利出場照常
	s, _ := dcStore(t, "AAA", func(cs []exchange.Candle) {
		sig := &cs[len(cs)-2]
		sig.High, sig.Close = 10.35, 10.3 // 突破 168 根高點 10.1,突破 K 小(v5 會過)
		cs[len(cs)-1].Open = 10.32
	})
	s.donchianV5Book = s.newDonchianV5Book()
	s.dcEng5 = &hourEngine{seeded: true}
	s.dcEng.seeded = true
	s.DonchianTick()
	if tr := s.donchianV5Book.trades; len(tr) != 0 {
		t.Fatalf("retired v5 must not enter: %+v", tr)
	}
	tr := &PaperTrade{ID: "x", Coin: "AAA", Dir: "long", Entry: 10.32, SL: 9.5, Status: "open", OpenTime: time.Now().Add(-time.Hour)}
	s.donchianV5Book.trades = []*PaperTrade{tr}
	s.dcMarkBook(s.donchianV5Book, map[string]float64{"AAA": tr.Entry * 1.2}, time.Now(), dcV4Lock)
	s.dcMarkBook(s.donchianV5Book, map[string]float64{"AAA": tr.Entry * 1.07}, time.Now(), dcV4Lock)
	if tr.Status != "closed" || tr.Outcome != "lock" {
		t.Fatalf("v5 lock exit: %+v", tr)
	}
}

func TestDonchianLockCooldown(t *testing.T) {
	s, cs := dcStore(t, "AAA", func(cs []exchange.Candle) {
		sig := &cs[len(cs)-2]
		sig.High, sig.Close = 10.35, 10.3
		cs[len(cs)-1].Open = 10.32
	})
	s.donchianV6Book = s.newDonchianV6Book()
	s.dcEng6 = &hourEngine{seeded: true}
	s.dcEng.seeded = true
	b := s.donchianV6Book
	cur := cs[len(cs)-1].Ts
	// 同方向 3 小時前鎖利出場 → 不進
	b.trades = []*PaperTrade{{ID: "a", Coin: "AAA", Dir: "long", Status: "closed", Outcome: "lock", CloseTime: tptr(time.UnixMilli(cur - 3*dcBarMs))}}
	tickUnretired(s)
	if len(b.trades) != 1 {
		t.Fatalf("lock cooldown should block re-entry, got %d", len(b.trades))
	}
	// 一般出場(通道)不冷卻 → 進
	b.trades = []*PaperTrade{{ID: "a", Coin: "AAA", Dir: "long", Status: "closed", Outcome: "channel", CloseTime: tptr(time.UnixMilli(cur - 3*dcBarMs))}}
	s.dcEng6.bucket = 0
	tickUnretired(s)
	if len(b.trades) != 2 {
		t.Fatalf("channel exit has no cooldown, got %d", len(b.trades))
	}
	// 49 小時前鎖利出場 → 冷卻過了 → 進
	b.trades = []*PaperTrade{{ID: "a", Coin: "AAA", Dir: "long", Status: "closed", Outcome: "lock", CloseTime: tptr(time.UnixMilli(cur - 49*dcBarMs))}}
	s.dcEng6.bucket = 0
	tickUnretired(s)
	if len(b.trades) != 2 {
		t.Fatalf("after 48h cooldown re-entry is allowed, got %d", len(b.trades))
	}
	// v2 沒有鎖利 → 不受影響
	if dcClosedRecently(nil, "AAA", "long", "lock", cur, dcLockCool) {
		t.Fatal("no trades → no cooldown")
	}
}

func TestDonchianV6Lock(t *testing.T) {
	tr := &PaperTrade{Dir: "long", Entry: 100, SL: 90}
	cases := []struct{ mfe, want float64 }{
		{9.9, 0},      // 還沒到 +10%
		{10, 105.5},   // +10% → 鎖 +5.5%
		{12.5, 106.5}, // +12% 那階 → +6.5%
		{15, 108},     // +15% → +8%
		{19, 108},     // +15%~+20% 之間維持 +8%
		{20, 111},     // +20% → 鎖 55% → +11%
		{40, 130},     // +30% 以上 → 鎖 75% → +30%
	}
	for _, c := range cases {
		if got := dcLockLevelS(tr, c.mfe, dcV6Lock); math.Abs(got-c.want) > 1e-9 {
			t.Fatalf("v6 mfe %v%%: lock %v, want %v", c.mfe, got, c.want)
		}
	}
	sh := &PaperTrade{Dir: "short", Entry: 100, SL: 110}
	if got := dcLockLevelS(sh, 10, dcV6Lock); math.Abs(got-94.5) > 1e-9 {
		t.Fatalf("v6 short +10%%: lock %v, want 94.5", got)
	}
	if dcLockLevelS(tr, 50, nil) != 0 {
		t.Fatal("no schedule → no lock")
	}
}

func TestDonchianV6Tick(t *testing.T) {
	// 突破 K 很大、ATR 很大 → 3×ATR 停損超過 10% → v6 改成 −10%
	s, cs := dcStore(t, "AAA", func(cs []exchange.Candle) {
		for i := len(cs) - 30; i < len(cs)-1; i++ {
			cs[i].High, cs[i].Low = 10.8, 9.2 // 全距 1.6 → ATR ≈ 1.6(16%)
		}
		sig := &cs[len(cs)-2]
		sig.High, sig.Close = 11.5, 11
		cs[len(cs)-1].Open = 11
	})
	s.donchianV6Book = s.newDonchianV6Book()
	s.dcEng6 = &hourEngine{seeded: true}
	s.dcEng.seeded = true
	tickUnretired(s)
	v1, v6 := s.donchianBook.trades, s.donchianV6Book.trades
	if len(v1) != 1 || len(v6) != 1 {
		t.Fatalf("both should enter: v1 %d v6 %d", len(v1), len(v6))
	}
	if v1[0].SL >= 9.9 {
		t.Fatalf("test setup: v1 stop should be wider than 10%%: %v", v1[0].SL)
	}
	if v6[0].SL != 9.9 || v6[0].ID != fmt.Sprintf("donchianv6|AAA|%d", cs[len(cs)-1].Ts) {
		t.Fatalf("v6 stop capped at −10%%: %+v", v6[0])
	}
	// 盤中:漲到 +12% → 鎖 +6.5%;跌回 +6% → 鎖利出場在 +6.5%
	tr := v6[0]
	s.dcMarkBook(s.donchianV6Book, map[string]float64{"AAA": 11 * 1.12}, time.Now(), dcV6Lock)
	s.dcMarkBook(s.donchianV6Book, map[string]float64{"AAA": 11 * 1.06}, time.Now(), dcV6Lock)
	if tr.Status != "closed" || tr.Outcome != "lock" || math.Abs(tr.Cur-roundPx(11*1.065)) > 1e-9 {
		t.Fatalf("v6 lock exit: %+v", tr)
	}
}

func TestDonchianRetailShift(t *testing.T) {
	at := int64(1_800_000_000_000) / dcBarMs * dcBarMs
	pts := []exchange.LSPoint{
		{Ts: at - 24*dcBarMs - 5*60_000, LongAccount: 0.60}, // 24h 前:多空比 1.5
		{Ts: at - 5*60_000, LongAccount: 0.62},              // 現在:多空比 ≈ 1.63
		{Ts: at + 5*60_000, LongAccount: 0.90},              // 進場之後的資料不能用
	}
	sh, cur, ok := dcRetailShift(pts, "long", at)
	want := math.Log(0.62/0.38) - math.Log(1.5)
	if !ok || math.Abs(sh-want) > 1e-12 || cur != 0.62 {
		t.Fatalf("long shift %v %v %v want %v", sh, cur, ok, want)
	}
	if sh2, _, _ := dcRetailShift(pts, "short", at); math.Abs(sh2+want) > 1e-12 {
		t.Fatalf("short shift should flip sign: %v", sh2)
	}
	// 缺 24h 前的資料 → ok=false(照常進場)
	if _, cur, ok := dcRetailShift(pts[1:], "long", at); ok || cur != 0.62 {
		t.Fatalf("missing old point should be !ok")
	}
	// 太舊(超過 15 分鐘)的不算
	if _, _, ok := dcRetailShift([]exchange.LSPoint{{Ts: at - 24*dcBarMs - 20*60_000, LongAccount: .6}, {Ts: at - 20*60_000, LongAccount: .6}}, "long", at); ok {
		t.Fatalf("stale points should be !ok")
	}
}

func TestDonchianV7Tick(t *testing.T) {
	// 同一個突破:散戶 24h 往做多方向擠(0.55 → 0.60,log 變化 ≈ 0.20)→ v7 不進,v6 照進;
	// 散戶往反方向(0.60 → 0.55)→ v7 也進,停損上限同 v6
	for _, tc := range []struct {
		from, to float64
		enter    bool
	}{{0.55, 0.60, false}, {0.60, 0.55, true}} {
		s, cs := dcStore(t, "AAA", func(cs []exchange.Candle) {
			for i := len(cs) - 30; i < len(cs)-1; i++ {
				cs[i].High, cs[i].Low = 10.8, 9.2
			}
			sig := &cs[len(cs)-2]
			sig.High, sig.Close = 11.5, 11
			cs[len(cs)-1].Open = 11
		})
		at := cs[len(cs)-1].Ts
		old := dcFetchLS
		dcFetchLS = func(*Store, string) ([]exchange.LSPoint, error) {
			return []exchange.LSPoint{{Ts: at - 24*dcBarMs, LongAccount: tc.from}, {Ts: at, LongAccount: tc.to}}, nil
		}
		s.donchianV6Book, s.dcEng6 = s.newDonchianV6Book(), &hourEngine{seeded: true}
		s.donchianV7Book, s.dcEng7 = s.newDonchianV7Book(), &hourEngine{seeded: true}
		s.dcEng.seeded = true
		tickUnretired(s)
		dcFetchLS = old
		v6, v7 := s.donchianV6Book.trades, s.donchianV7Book.trades
		if len(v6) != 1 {
			t.Fatalf("v6 should enter: %d", len(v6))
		}
		if tc.enter != (len(v7) == 1) {
			t.Fatalf("retail %v→%v: v7 entered %d, want enter=%v", tc.from, tc.to, len(v7), tc.enter)
		}
		if tc.enter && (v7[0].SL != 9.9 || v7[0].LongAcct != tc.to) {
			t.Fatalf("v7 trade: %+v", v7[0])
		}
	}
}

func TestHourBarsShared(t *testing.T) {
	// 同一小時第一次抓到新棒就記住:之後快取過期 / 抓到舊資料,後面的版本還是拿得到同一份
	s, cs := dcStore(t, "AAA", func([]exchange.Candle) {})
	now := time.Now()
	c1, f1, ok := s.hourBars("AAA", now)
	if !ok || f1.Ts != cs[len(cs)-1].Ts || len(c1) != len(cs)-1 {
		t.Fatalf("first fetch should be ok")
	}
	s.candleCache = newTTLCache(time.Hour)
	s.candleCache.get(fmt.Sprintf("%s|1h|%d", "AAA", dcKlines), func() (any, error) { return cs[:len(cs)-1], nil }) // 舊的(沒有新棒)
	if _, f2, ok := s.hourBars("AAA", now); !ok || f2.Ts != f1.Ts {
		t.Fatalf("later runner should reuse this hour's bars")
	}
	// 沒抓到過的幣:舊資料 → ok=false(下一分鐘再試),不會被記住
	s.candleCache.get(fmt.Sprintf("%s|1h|%d", "BBB", dcKlines), func() (any, error) { return cs[:len(cs)-1], nil })
	if _, _, ok := s.hourBars("BBB", now); ok {
		t.Fatalf("stale bars must not be ok")
	}
	// 下一小時重新抓
	if _, _, ok := s.hourBars("AAA", now.Add(time.Hour)); ok {
		t.Fatalf("next hour must not reuse last hour's bars")
	}
}

func TestDonchianTickIsolatesPanicAndDiag(t *testing.T) {
	// v2 出錯(壞掉的持倉資料)不能拖垮 v8;v2 的鎖要放掉;頁面診斷記下錯誤與 v8 的訊號 / 進場數
	s, _ := dcStore(t, "AAA", func(cs []exchange.Candle) {
		for i := len(cs) - 30; i < len(cs)-1; i++ {
			cs[i].High, cs[i].Low = 10.8, 9.2
		}
		sig := &cs[len(cs)-2]
		sig.High, sig.Close = 11.5, 11
		cs[len(cs)-1].Open = 11
	})
	s.donchianBook = nil
	s.donchianV2Book, s.dcEng2 = s.newDonchianV2Book(), &hourEngine{seeded: true}
	s.donchianV2Book.trades = []*PaperTrade{nil}
	s.donchianV8Book, s.dcEng8 = s.newDonchianV8Book(), &hourEngine{seeded: true}
	s.DonchianTick()
	if !s.donchianV2Book.mu.TryLock() {
		t.Fatalf("v2 lock must be released after a panic")
	}
	s.donchianV2Book.mu.Unlock()
	if d := s.donchianV2Book.dcDiag; d == nil || d.Err == "" {
		t.Fatalf("v2 diag should record the error: %+v", d)
	}
	if len(s.donchianV8Book.trades) != 1 {
		t.Fatalf("v8 should still enter")
	}
	d := s.donchianV8Book.dcDiag
	if d == nil || d.Coins != 1 || d.Done != 1 || d.Sigs != 1 || d.Entered != 1 || d.Boot || d.Disabled {
		t.Fatalf("v8 diag: %+v", d)
	}
}

func TestDonchianV8EarlyFloor(t *testing.T) {
	tr := &PaperTrade{Dir: "long", Entry: 100, SL: 90}
	for _, c := range []struct{ mfe, want float64 }{
		{2.9, 0}, {3, 100.2}, {4.9, 100.2}, {5, 102}, {8, 104}, {10, 105.5}, {15, 108}, {20, 111}, {40, 130},
	} {
		if got := dcLockLevelS(tr, c.mfe, dcV8Lock); math.Abs(got-c.want) > 1e-9 {
			t.Fatalf("v8 lock at mfe %v: got %v want %v", c.mfe, got, c.want)
		}
	}
	sh := &PaperTrade{Dir: "short", Entry: 100, SL: 110}
	if got := dcLockLevelS(sh, 5, dcV8Lock); math.Abs(got-98) > 1e-9 {
		t.Fatalf("short +5%% → stop at 98, got %v", got)
	}
}

func TestDonchianV8LockAtClose(t *testing.T) {
	// 盤中碰到 +3.5% 又回到 +0.1%:v8(收盤後才更新)不出場;v6 式(盤中即時)的同一套階梯會出場
	mk := func() (*microBook, *PaperTrade) {
		b := &microBook{name: "donchianv8"}
		tr := &PaperTrade{ID: "x", Coin: "AAA", Dir: "long", Entry: 100, SL: 90, Status: "open", OpenTime: time.Now().Add(-2 * time.Hour)}
		b.trades = []*PaperTrade{tr}
		return b, tr
	}
	s := &Store{}
	b, tr := mk()
	s.dcMarkBookX(b, map[string]float64{"AAA": 103.5}, time.Now(), dcV8Lock, true)
	s.dcMarkBookX(b, map[string]float64{"AAA": 100.1}, time.Now(), dcV8Lock, true)
	if tr.Status != "open" {
		t.Fatalf("atClose: intrabar spike must not arm the floor: %+v", tr)
	}
	b2, tr2 := mk()
	s.dcMarkBookX(b2, map[string]float64{"AAA": 103.5}, time.Now(), dcV8Lock, false)
	s.dcMarkBookX(b2, map[string]float64{"AAA": 100.1}, time.Now(), dcV8Lock, false)
	if tr2.Status != "closed" || tr2.Outcome != "lock" {
		t.Fatalf("live-lock variant should exit at +0.2%%: %+v", tr2)
	}
	// 收盤後算好的保護線(已收 K 的最大獲利 +3.5% → +0.2%)生效後,盤中碰到就出
	closed := []exchange.Candle{{Ts: tr.OpenTime.UnixMilli(), Open: 100, High: 103.5, Low: 99.5, Close: 101}}
	tr.LockExit = dcLockLevelS(tr, dcClosedMFE(tr, closed), dcV8Lock)
	if math.Abs(tr.LockExit-100.2) > 1e-9 {
		t.Fatalf("closed-bar MFE floor: %v", tr.LockExit)
	}
	s.dcMarkBookX(b, map[string]float64{"AAA": 100.1}, time.Now(), dcV8Lock, true)
	if tr.Status != "closed" || tr.Outcome != "lock" || math.Abs(tr.Cur-100.2) > 1e-9 {
		t.Fatalf("armed floor should exit at +0.2%%: %+v", tr)
	}
}

func TestDonchianV9WidthAndRetired(t *testing.T) {
	// 突破前 7 天:窄盤整(9.2~10.8,寬 17%)→ v9 的訊號成立;但 v3~v7、v9 都已停用 → 不進
	s, _ := dcStore(t, "AAA", func(cs []exchange.Candle) {
		for i := range cs[:len(cs)-1] {
			cs[i].High, cs[i].Low = 10.8, 9.2
		}
		sig := &cs[len(cs)-2]
		sig.High, sig.Close = 11.5, 11
		cs[len(cs)-1].Open = 11
	})
	closed := func() []exchange.Candle { c, _, _ := s.hourBars("AAA", time.Now()); return c }()
	if w := dcChanWidthPct(closed, dcEntryN); math.Abs(w-(10.8/9.2-1)*100) > 1e-9 {
		t.Fatalf("width %v", w)
	}
	s.donchianBook = nil
	s.donchianV9Book, s.dcEng9 = s.newDonchianV9Book(), &hourEngine{seeded: true}
	s.donchianV4Book, s.dcEng4 = s.newDonchianV4Book(), &hourEngine{seeded: true}
	s.donchianV5Book, s.dcEng5 = s.newDonchianV5Book(), &hourEngine{seeded: true}
	s.donchianV3Book, s.dcEng3 = s.newDonchianV3Book(), &hourEngine{seeded: true}
	s.donchianV6Book, s.dcEng6 = s.newDonchianV6Book(), &hourEngine{seeded: true}
	s.donchianV7Book, s.dcEng7 = s.newDonchianV7Book(), &hourEngine{seeded: true}
	s.donchianV8Book, s.dcEng8 = s.newDonchianV8Book(), &hourEngine{seeded: true}
	s.DonchianTick()
	if _, _, _, ok := dcSignalV9(closed, nil); !ok {
		t.Fatalf("narrow-range breakout should pass v9")
	}
	for _, r := range s.dcRunners() {
		if want := r.b.name == "donchianv8"; r.retired == want || (len(r.b.trades) == 1) != want {
			t.Fatalf("%s: retired %v, trades %d", r.b.name, r.retired, len(r.b.trades))
		}
	}
	if d := s.donchianV4Book.dcDiag; d == nil || !d.Retired {
		t.Fatalf("v4 diag should say retired: %+v", d)
	}
	// 寬盤整(> 25%)→ v9 不進
	wide := append([]exchange.Candle(nil), closed...)
	for i := len(wide) - 100; i < len(wide)-1; i++ {
		wide[i].Low = 5
	}
	if _, _, _, ok := dcSignalV9(wide, nil); ok {
		t.Fatalf("wide range must not pass v9")
	}
}

func TestDonchianLockAlreadyThrough(t *testing.T) {
	// 進場那根最高 +31%(鎖利線算出來在 +23.25%),但下一根開盤已經跌到 +16%
	// → 以開盤價出場,不能記成鎖利價;開盤還在線上 → 不出場,線留給盤中檢查
	for _, dir := range []string{"long", "short"} {
		tr := &PaperTrade{Dir: dir, Entry: 100, SL: 90, OpenTime: time.UnixMilli(0).UTC()}
		bar, thru, above := exchange.Candle{Open: 100, High: 131, Low: 99, Close: 116}, 116.0, 125.0
		if dir == "short" {
			tr.SL = 110
			bar, thru, above = exchange.Candle{Open: 100, High: 101, Low: 69, Close: 84}, 84, 75
		}
		cs := []exchange.Candle{bar}
		px, out, at, _, hit := dcExitScanP(tr, cs, &exchange.Candle{Ts: dcBarMs, Open: thru}, dcExitN, dcATRK, dcV8Lock)
		if !hit || out != "lock" || px != thru || at.UnixMilli() != dcBarMs {
			t.Fatalf("%s already through: px %v out %q at %v hit %v", dir, px, out, at, hit)
		}
		if _, _, _, _, hit := dcExitScanP(tr, cs, &exchange.Candle{Ts: dcBarMs, Open: above}, dcExitN, dcATRK, dcV8Lock); hit {
			t.Fatalf("%s: price still beyond the lock line must stay open", dir)
		}
	}
}

func TestDonchianV10Market(t *testing.T) {
	// v10 = v8 + 24h 上漲的幣超過 60% 就不做多;做空不受影響;資料不夠也不做多
	for _, tc := range []struct {
		dir       string
		up, total int
		enter     bool
	}{{"long", 61, 100, false}, {"long", 60, 100, true}, {"short", 100, 100, true}, {"long", 0, 99, false}} {
		s, cs := dcStore(t, "AAA", func(cs []exchange.Candle) {
			sig, px := &cs[len(cs)-2], 10.3
			sig.High = 10.35
			if tc.dir == "short" {
				px, sig.High, sig.Low = 9.7, 10, 9.65
			}
			sig.Close, cs[len(cs)-1].Open = px, px
		})
		s.donchianBook = nil
		s.donchianV8Book, s.dcEng8 = s.newDonchianV8Book(), &hourEngine{seeded: true}
		s.donchianV10Book, s.dcEng10 = s.newDonchianV10Book(), &hourEngine{seeded: true}
		// 大盤:其他幣直接放進這一小時共用的 K;AAA 自己也算一個(做多突破 = 上漲)
		self := 0
		if tc.dir == "long" {
			self = 1
		}
		coins := []string{"AAA"}
		s.dcHourBkt, s.dcHourBars = cs[len(cs)-1].Ts, map[string][]exchange.Candle{}
		for i := 1; i < tc.total; i++ {
			c := fmt.Sprintf("M%d", i)
			bars := flatBars(cs[0].Ts, dcKlines)
			if i <= tc.up-self {
				bars[dcKlines-2].Close += 0.05
			} else {
				bars[dcKlines-2].Close -= 0.05
			}
			coins, s.dcHourBars[c] = append(coins, c), bars
		}
		s.donchianV10Book.universe = func() []string { return coins }
		s.DonchianTick()
		var n int
		for _, tr := range s.donchianV10Book.trades {
			if tr.Coin == "AAA" && tr.Dir == tc.dir {
				n++
			}
		}
		if len(s.donchianV8Book.trades) != 1 || (n == 1) != tc.enter {
			t.Fatalf("%+v: v8 %d, v10 AAA %d", tc, len(s.donchianV8Book.trades), n)
		}
		if d := s.donchianV10Book.dcDiag; (d.Market == 1) == tc.enter {
			t.Fatalf("%+v: diag %+v", tc, d)
		}
	}
	if !observeOnlyBooks["donchianv10"] {
		t.Fatal("v10 must be observe-only")
	}
}
