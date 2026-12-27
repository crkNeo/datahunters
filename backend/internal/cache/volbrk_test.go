package cache

import (
	"fmt"
	"testing"
	"time"

	"datahunter/internal/exchange"
)

// vbDaily 造 n 根日 K(收盤 100),最後一根 = day 那天(開盤 100)。
func vbDaily(day int64, n int) []exchange.Candle {
	cs := make([]exchange.Candle, n)
	for i := range cs {
		cs[i] = exchange.Candle{Ts: day - int64(n-1-i)*vbDayMs, Open: 100, High: 102, Low: 98, Close: 100}
	}
	return cs
}

func TestVolBrkPlan(t *testing.T) {
	day := int64(100) * vbDayMs
	d := vbDaily(day, 25)
	d[23] = exchange.Candle{Ts: d[23].Ts, Open: 100, High: 110, Low: 100, Close: 105} // 前一日:振幅 10、收在均線上
	d[24].Open = 106
	p, trend, ready := vbPlanOf(d, day)
	if !ready || !trend || p.Upper != 111 || p.Lower != 101 {
		t.Fatalf("plan: %+v trend=%v ready=%v", p, trend, ready)
	}
	d[23].Close = 99 // 收在 20 日均線(約 99.95)之下 → 今天不做多
	if _, trend, _ := vbPlanOf(d, day); trend {
		t.Fatal("below MA20 → no long today")
	}
	if _, _, ready := vbPlanOf(d, day+vbDayMs); ready {
		t.Fatal("today's daily bar missing → not ready")
	}
	if _, _, ready := vbPlanOf(d[5:], day); ready {
		t.Fatal("needs 20 prior days")
	}
}

func TestVolBrkReplay(t *testing.T) {
	p := vbPlan{Day: 0, Upper: 110, Lower: 90}
	bar := func(i int, o, h, l float64) exchange.Candle {
		return exchange.Candle{Ts: int64(i) * dcBarMs, Open: o, High: h, Low: l, Close: o}
	}
	cases := []struct {
		name  string
		hours []exchange.Candle
		state int
		px    float64
	}{
		{"還在等", []exchange.Candle{bar(0, 100, 105, 95), bar(1, 100, 109, 91)}, vbWait, 0},
		{"碰上緣", []exchange.Candle{bar(0, 100, 105, 95), bar(1, 105, 112, 104)}, vbFilled, 110},
		{"跳空在上緣之上 → 開盤價", []exchange.Candle{bar(0, 100, 105, 95), bar(1, 113, 115, 112)}, vbFilled, 113},
		{"同一根碰兩條線", []exchange.Candle{bar(0, 100, 111, 89)}, vbDead, 0},
		{"先碰下緣", []exchange.Candle{bar(0, 100, 105, 89), bar(1, 100, 120, 99)}, vbDead, 0},
		{"隔天的 K 不算", []exchange.Candle{bar(24, 100, 120, 99)}, vbWait, 0},
	}
	for _, c := range cases {
		st, px, _ := vbReplay(c.hours, p)
		if st != c.state || px != c.px {
			t.Fatalf("%s: state=%d px=%v", c.name, st, px)
		}
	}
}

// vbStore:coin 今天的 1h K(結尾是這個小時還在走的那根)+ 日 K 放進快取。
func vbStore(t *testing.T, coin string, mod func(hours, daily []exchange.Candle)) (*Store, int64) {
	t.Helper()
	s := &Store{candleCache: newTTLCache(time.Hour), coins: []string{coin},
		symTypes: map[string]string{}, symTime: time.Now()}
	now := time.Now().UnixMilli()
	day := now / vbDayMs * vbDayMs
	cur := now / dcBarMs * dcBarMs
	hours := flatBars(cur-int64(dcKlines-1)*dcBarMs, dcKlines)
	for i := range hours {
		hours[i].Open, hours[i].High, hours[i].Low, hours[i].Close = 100, 100.5, 99.5, 100
	}
	daily := vbDaily(day, vbDailyN)
	daily[vbDailyN-2] = exchange.Candle{Ts: day - vbDayMs, Open: 100, High: 104, Low: 100, Close: 103} // 振幅 4 → 上緣 102、下緣 98
	mod(hours, daily)
	s.candleCache.get(fmt.Sprintf("%s|1h|%d", coin, dcKlines), func() (any, error) { return hours, nil })
	s.candleCache.get(fmt.Sprintf("%s|1d|%d", coin, vbDailyN), func() (any, error) { return daily, nil })
	s.volBrkV2Book = s.newVolBrkV2Book()
	s.volBrkV2Book.universe = func() []string { return []string{coin} }
	s.vbEng2 = &hourEngine{seeded: true}
	s.vbDay = vbDayPool{Day: day, From: day, Coins: []string{coin}}
	return s, day
}

func TestVolBrkTickPendingThenFill(t *testing.T) {
	s, day := vbStore(t, "AAA", func(_, _ []exchange.Candle) {})
	b := s.volBrkV2Book
	s.VolBrkTick()
	if len(b.trades) != 1 || b.trades[0].Status != "pending" || b.trades[0].Entry != 102 {
		t.Fatalf("no touch yet → one pending plan at the upper line: %+v", b.trades)
	}
	if time.Now().UnixMilli()-day < dcBarMs {
		t.Skip("UTC 第一個小時內今天還沒有已收的 1h K,觸價那段測不到")
	}
	// 今天最新一根已收的 1h 碰到上緣 → 成交、待觸發的計畫拿掉
	s2, _ := vbStore(t, "AAA", func(hours, _ []exchange.Candle) { hours[len(hours)-2].High = 102.5 })
	s2.VolBrkTick()
	tr := s2.volBrkV2Book.trades
	if len(tr) != 1 || tr[0].Status != "open" || tr[0].Entry != 102 || tr[0].ID != fmt.Sprintf("volbrkv2|AAA|%d", day) {
		t.Fatalf("fill at the upper line: %+v", tr)
	}
	s2.vbEng2.bucket = 0
	s2.VolBrkTick() // 每天最多一筆
	if len(s2.volBrkV2Book.trades) != 1 {
		t.Fatal("one trade per day")
	}
}

func TestVolBrkTickTrendOffAndEOD(t *testing.T) {
	s, day := vbStore(t, "AAA", func(_, daily []exchange.Candle) { daily[vbDailyN-2].Close = 99 })
	b := s.volBrkV2Book
	// 昨天的持倉 → 換日用昨天的收盤平倉
	b.trades = []*PaperTrade{{ID: "y", Coin: "AAA", Dir: "long", Entry: 100, Status: "open", OpenTime: time.UnixMilli(day - 5*dcBarMs)}}
	s.VolBrkTick()
	if len(b.trades) != 1 {
		t.Fatalf("trend off: no plan for today, got %d", len(b.trades))
	}
	if tr := b.trades[0]; tr.Status != "closed" || tr.Outcome != "eod" || tr.Cur != 99 || tr.CloseTime.UnixMilli() != day {
		t.Fatalf("yesterday's trade should close at yesterday's close: %+v", tr)
	}
}

func TestVolBrkFillDD(t *testing.T) {
	m := func(o, h, l, c float64) exchange.Candle { return exchange.Candle{Open: o, High: h, Low: l, Close: c} }
	// 先在 95 晃(買進之前的低點不算)→ 第 3 分鐘碰到 100(收 100.5)→ 之後最低 98
	ms := []exchange.Candle{m(97, 98, 95, 97), m(97, 99, 96, 98.5), m(98.5, 100.2, 98, 100.5), m(100.5, 101, 98, 99), m(99, 100, 99, 99.5)}
	if dd := fillDD(ms, 100, 100); dd != -2 {
		t.Fatalf("drawdown after the touch = %v, want -2", dd)
	}
	// 碰到那一分鐘收盤就在進場價之下 → 用收盤
	if dd := fillDD([]exchange.Candle{m(99, 100.1, 98, 99.4)}, 100, 100); dd != -0.6 {
		t.Fatalf("touch-minute close = %v, want -0.6", dd)
	}
	// 跳空:開盤就在上緣之上 → 那一分鐘的低點也算
	if dd := fillDD([]exchange.Candle{m(103, 104, 101, 103.5)}, 100, 103); dd != -1.94 {
		t.Fatalf("gap fill = %v, want -1.94", dd)
	}
	// 一路漲 → 0
	if dd := fillDD([]exchange.Candle{m(99, 100.5, 99, 100.4), m(100.4, 102, 100.2, 101.5)}, 100, 100); dd != 0 {
		t.Fatalf("no drawdown = %v", dd)
	}
}

func TestVolBrkMaxDD(t *testing.T) {
	day := int64(200) * vbDayMs
	tr := &PaperTrade{Dir: "long", Entry: 100, OpenTime: time.UnixMilli(day + 3*dcBarMs)}
	bars := []exchange.Candle{
		{Ts: day + 3*dcBarMs, Low: 90},         // 進場那一小時:低點可能在買進前,不算
		{Ts: day + 4*dcBarMs, Low: 97},         // −3%
		{Ts: day + 9*dcBarMs, Low: 98.5},       //
		{Ts: day + vbDayMs + dcBarMs, Low: 80}, // 隔天(已換日平倉):不算
	}
	vbMaxDD(tr, bars)
	if tr.MaxDD != -3 {
		t.Fatalf("max drawdown = %v, want -3", tr.MaxDD)
	}
	tr.MaxDD = -5 // 已經記到更深 → 不會被改淺
	vbMaxDD(tr, bars)
	if tr.MaxDD != -5 {
		t.Fatal("drawdown only goes deeper")
	}
}

func TestVolBrkMaxGainPeak(t *testing.T) {
	day := int64(200) * vbDayMs
	tr := &PaperTrade{Dir: "long", Entry: 100, OpenTime: time.UnixMilli(day + 3*dcBarMs)}
	bars := []exchange.Candle{
		{Ts: day + 2*dcBarMs, High: 150},         // 進場前:不算
		{Ts: day + 3*dcBarMs, High: 101.2},       // 進場那一小時:算(高點一定在碰上緣之後)
		{Ts: day + 6*dcBarMs, High: 104.4},       // 最高 +4.4%(四捨五入,不會變 4.39)
		{Ts: day + 9*dcBarMs, High: 104.4},       // 一樣高:時間維持較早那根
		{Ts: day + vbDayMs + dcBarMs, High: 130}, // 隔天(已換日平倉):不算
	}
	vbMaxGain(tr, bars)
	if tr.MaxGain != 4.4 || tr.PeakMs != day+6*dcBarMs {
		t.Fatalf("max gain %v at %v, want 4.4 at bar 6", tr.MaxGain, tr.PeakMs)
	}
	tr2 := &PaperTrade{Dir: "long", Entry: 100, OpenTime: time.UnixMilli(day + 3*dcBarMs)}
	vbMaxGain(tr2, bars[:2])
	if tr2.MaxGain != 1.2 || tr2.PeakMs != day+3*dcBarMs {
		t.Fatalf("peak in the fill hour: %v at %v", tr2.MaxGain, tr2.PeakMs)
	}
}

func TestVolBrkV2Pool(t *testing.T) {
	day := int64(300) * vbDayMs
	coins := []string{"AAA"}
	b := &microBook{name: "volbrkv2", universe: func() []string { return coins }}
	at := func(m int64) time.Time { return time.UnixMilli(day + m*60_000).UTC() }
	s := &Store{}
	if p := s.vbPool(b, at(1)); p.From != day || len(p.Coins) != 1 {
		t.Fatalf("snapshot at the day change: %+v", p)
	}
	coins = []string{"AAA", "PUMP"} // 白天才擠進前 200 → 今天不加
	if p := s.vbPool(b, at(600)); len(p.Coins) != 1 {
		t.Fatalf("pool must stay fixed during the day: %+v", p)
	}
	if p := s.vbPool(b, at(24*60+1)); len(p.Coins) != 2 || p.From != day+vbDayMs {
		t.Fatalf("next day takes a new pool: %+v", p)
	}
	// 換日時沒開機、14:20 才固定 → 15:00 之後觸價才算
	if p := (&Store{}).vbPool(b, at(14*60+20)); p.From != day+15*dcBarMs {
		t.Fatalf("late snapshot: %+v", p)
	}
	coins = nil // 排名還沒抓到 → 不固定
	s3 := &Store{}
	if p := s3.vbPool(b, at(1)); len(p.Coins) != 0 || s3.vbDay.Day != 0 {
		t.Fatalf("no ranking yet → no snapshot: %+v", p)
	}
}

func TestVolBrkV2NoBackfillAndRetired(t *testing.T) {
	touch := func(hours, _ []exchange.Candle) { hours[len(hours)-2].High = 102.5 }
	s, day := vbStore(t, "AAA", touch)
	if time.Now().UnixMilli()-day < dcBarMs {
		t.Skip("UTC 第一個小時內今天還沒有已收的 1h K")
	}
	// 幣池在觸價之後才固定 → 不補記
	s.vbDay.From = time.Now().UnixMilli() / dcBarMs * dcBarMs
	s.VolBrkTick()
	if n := len(s.volBrkV2Book.trades); n != 0 {
		t.Fatalf("touch before the pool was fixed must not be backfilled, got %d", n)
	}
	// 手上有昨天的單、但不在今天幣池裡 → 只平倉、不進;v1 已停用 → 不進
	s, _ = vbStore(t, "AAA", touch)
	s.vbDay.Coins = nil
	s.volBrkV2Book.trades = []*PaperTrade{{ID: "y", Coin: "AAA", Dir: "long", Entry: 100, Status: "open", OpenTime: time.UnixMilli(day - 5*dcBarMs)}}
	s.volBrkBook, s.vbEng = s.newVolBrkBook(), &hourEngine{seeded: true}
	s.volBrkBook.universe = func() []string { return []string{"AAA"} }
	s.VolBrkTick()
	if tr := s.volBrkV2Book.trades; len(tr) != 1 || tr[0].Outcome != "eod" || len(s.volBrkBook.trades) != 0 {
		t.Fatalf("v2 %d v1 %d, want none", len(s.volBrkV2Book.trades), len(s.volBrkBook.trades))
	}
	if !observeOnlyBooks["volbrkv2"] {
		t.Fatal("v2 must be observe-only")
	}
}

func TestVolBrkV2TakeProfit(t *testing.T) {
	day := int64(200) * vbDayMs
	mk := func() *PaperTrade {
		return &PaperTrade{ID: "x", Coin: "AAA", Dir: "long", Entry: 100, TP: 120, Status: "open", OpenTime: time.UnixMilli(day + 3*dcBarMs)}
	}
	bar := func(h int64, o, hi, lo float64) exchange.Candle {
		return exchange.Candle{Ts: day + h*dcBarMs, Open: o, High: hi, Low: lo, Close: o}
	}
	for _, c := range []struct {
		name string
		bars []exchange.Candle
		px   float64 // 0 = 不出場
	}{
		{"進場那根就碰到", []exchange.Candle{bar(3, 99, 121, 98)}, 120},
		{"進場前的高點不算", []exchange.Candle{bar(2, 99, 130, 98), bar(3, 99, 110, 98)}, 0},
		{"之後跳空 → 開盤價", []exchange.Candle{bar(3, 99, 110, 98), bar(4, 125, 130, 90)}, 125},
		{"隔天才碰到不算", []exchange.Candle{bar(3, 99, 110, 98), bar(24, 119, 130, 118)}, 0},
	} {
		tr := mk()
		hit := vbSettle(tr, c.bars)
		if hit != (c.px > 0) || (hit && (tr.Outcome != "tp" || tr.Cur != c.px || tr.MaxDD != 0)) {
			t.Fatalf("%s: %+v", c.name, tr)
		}
	}
	// 盤中即時價碰到 → 以止盈價出場;換日後的價格不算
	for _, h := range []int64{5, 24} {
		tr := mk()
		(&Store{}).vbMark(&microBook{name: "volbrkv2", trades: []*PaperTrade{tr}}, map[string]float64{"AAA": 121}, time.UnixMilli(day+h*dcBarMs))
		if (tr.Status == "closed") != (h == 5) || (h == 5 && tr.PnLPct != 20) {
			t.Fatalf("mark at hour %d: %+v", h, tr)
		}
	}
}
