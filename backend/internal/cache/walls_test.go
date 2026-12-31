package cache

import (
	"encoding/json"
	"strings"
	"testing"
	"time"

	"datahunter/internal/exchange"
)

func TestNiceStep(t *testing.T) {
	for _, c := range []struct{ mid, want float64 }{
		{47000, 50}, {1500, 2}, {0.05, 0.00005}, {3.2, 0.005}, {120, 0.1},
	} {
		if got := niceStep(c.mid); got < c.want*0.999 || got > c.want*1.001 {
			t.Errorf("niceStep(%v)=%v want %v", c.mid, got, c.want)
		}
	}
}

// 做一本假的書:買單 99.9 往下、賣單 100.1 往上,每 0.1 一檔、每檔 1000 美元左右;指定價位放大單。
func fakeBook(bigBid, bigAsk map[float64]float64) (bids, asks []exchange.BookLevel) {
	for i := 0; i < 60; i++ {
		p := 99.9 - float64(i)*0.1
		q := 10.0
		if v, ok := bigBid[wround(p)]; ok {
			q = v
		}
		bids = append(bids, exchange.BookLevel{Px: wround(p), Qty: q})
		pa := 100.1 + float64(i)*0.1
		qa := 10.0
		if v, ok := bigAsk[wround(pa)]; ok {
			qa = v
		}
		asks = append(asks, exchange.BookLevel{Px: wround(pa), Qty: qa})
	}
	return
}

func wround(v float64) float64 { return float64(int64(v*100+0.5)) / 100 }

func newTestWalls() *wallsEngine {
	return &wallsEngine{depth: exchange.NewDepthBooks(nil), coins: map[string]*wallCoin{}, steps: map[string]float64{},
		track: map[string]*wallTrack{}, okx: map[string]okxBook{}, heat: map[string]*heatRing{}, universe: []string{"AAA"}}
}

func TestWallBucketsAndQuery(t *testing.T) {
	e := newTestWalls()
	now := time.Unix(1_700_000_000, 0)
	bids, asks := fakeBook(map[float64]float64{98: 200}, map[float64]float64{103: 80})
	c := e.buildWallCoin("AAA", "binance", bids, asks, now)
	if c == nil || c.Step != 0.1 || c.Mid != 100 {
		t.Fatalf("coin %+v", c)
	}
	if c.BidCov < 5.8 || c.AskCov < 5.8 {
		t.Fatalf("coverage %v %v", c.BidCov, c.AskCov)
	}
	if med := wallMedian(c, 5); med < 990 || med > 1050 {
		t.Fatalf("median %v", med)
	}
	e.coins["AAA"] = c
	e.trackCoin("AAA", c, now)
	s := &Store{walls: e}
	r := s.Walls(WallQuery{Range: 5, Mult: 5, Top: 3})
	if len(r.Rows) != 1 {
		t.Fatalf("rows %d", len(r.Rows))
	}
	row := r.Rows[0]
	if len(row.Bids) != 1 || row.Bids[0].Px != 98 || row.Bids[0].USD < 19000 || row.Bids[0].Dist < 1.9 || row.Bids[0].Dist > 2.1 {
		t.Fatalf("bid walls %+v", row.Bids)
	}
	if len(row.Asks) != 1 || row.Asks[0].Px != 103 {
		t.Fatalf("ask walls %+v", row.Asks)
	}
	if row.Near < 1.9 || row.Near > 2.1 {
		t.Fatalf("near %v", row.Near)
	}
	// 門檻調高:8 倍以上只剩買牆(約 20 倍);賣牆約 8.2 倍
	if r := s.Walls(WallQuery{Range: 5, Mult: 10, Top: 3}); len(r.Rows[0].Asks) != 0 || len(r.Rows[0].Bids) != 1 {
		t.Fatal("mult filter")
	}
	// 範圍縮到 ±1%:兩道牆都在範圍外
	if r := s.Walls(WallQuery{Range: 1, Mult: 5, Top: 3}); r.Rows[0].Near != -1 {
		t.Fatal("range filter")
	}
	// 最低金額
	if r := s.Walls(WallQuery{Range: 5, Mult: 5, MinUSD: 10000, Top: 3}); len(r.Rows[0].Asks) != 0 || len(r.Rows[0].Bids) != 1 {
		t.Fatal("min usd filter")
	}
	// 掛多久:剛出現,要求 60 秒以上就看不到
	if r := s.Walls(WallQuery{Range: 5, Mult: 5, MinAge: 60, Top: 3}); r.Rows[0].Near != -1 {
		t.Fatal("min age filter")
	}
}

func TestWallTrackLifecycle(t *testing.T) {
	e := newTestWalls()
	t0 := time.Unix(1_700_000_000, 0)
	step := func(at time.Time, bigBid, bigAsk map[float64]float64) {
		bids, asks := fakeBook(bigBid, bigAsk)
		c := e.buildWallCoin("AAA", "binance", bids, asks, at)
		e.coins["AAA"] = c
		e.trackCoin("AAA", c, at)
	}
	both := func() (map[float64]float64, map[float64]float64) {
		return map[float64]float64{98: 200}, map[float64]float64{103: 80}
	}
	for i := 0; i <= 12; i++ { // 兩道牆掛 2 分鐘
		b, a := both()
		step(t0.Add(time.Duration(i)*10*time.Second), b, a)
	}
	if len(e.track) != 2 {
		t.Fatalf("tracking %d", len(e.track))
	}
	// 賣牆被撤:價格沒到 103 → pulled;短暫抽單 20 秒內又掛回不算結束
	b, _ := both()
	step(t0.Add(130*time.Second), b, nil)
	b, a := both()
	step(t0.Add(140*time.Second), b, a)
	if len(e.hist) != 0 {
		t.Fatal("flicker should not end the wall")
	}
	for i := 15; i <= 19; i++ {
		b, _ := both()
		step(t0.Add(time.Duration(i)*10*time.Second), b, nil)
	}
	if len(e.hist) != 1 || e.hist[0].Side != "ask" || e.hist[0].End != "pulled" {
		t.Fatalf("hist %+v", e.hist)
	}
	e.lastScan = t0.Add(190 * time.Second)
	s := &Store{walls: e}
	if h := s.WallHistory("AAA", time.Hour, 5, 0, 0); len(h) != 2 {
		t.Fatalf("history %d", len(h))
	}
	if h := s.WallHistory("", time.Hour, 5, 0, 130); len(h) != 2 { // 賣牆掛了 140 秒、買牆 190 秒
		t.Fatalf("history min age %d", len(h))
	}
	if h := s.WallHistory("", time.Hour, 5, 0, 150); len(h) != 1 || h[0].Side != "bid" || h[0].Status != "live" {
		t.Fatalf("history min age 150: %+v", h)
	}
}

func TestWallFilledWhenPriceReaches(t *testing.T) {
	e := newTestWalls()
	t0 := time.Unix(1_700_000_000, 0)
	mk := func(at time.Time, shift float64, big bool) {
		bids, asks := fakeBook(nil, nil)
		if big {
			for i := range bids {
				if bids[i].Px == 98 {
					bids[i].Qty = 200
				}
			}
		}
		for i := range bids { // 整本往下平移(價格跌到牆)
			bids[i].Px = wround(bids[i].Px - shift)
		}
		for i := range asks {
			asks[i].Px = wround(asks[i].Px - shift)
		}
		c := e.buildWallCoin("AAA", "binance", bids, asks, at)
		e.coins["AAA"] = c
		e.trackCoin("AAA", c, at)
	}
	for i := 0; i < 6; i++ {
		mk(t0.Add(time.Duration(i)*10*time.Second), 0, true)
	}
	// 價格跌到 98 附近(最高買價 97.9),牆同時消失 → 被吃掉
	for i := 6; i < 10; i++ {
		mk(t0.Add(time.Duration(i)*10*time.Second), 2.0, false)
	}
	if len(e.hist) != 1 || e.hist[0].End != "filled" {
		t.Fatalf("hist %+v", e.hist)
	}
}

// 沒有牆的幣:bids / asks 要是空陣列,JSON 不能是 null(前端會讀 .length 直接壞掉)
func TestWallsNoNullJSON(t *testing.T) {
	e := newTestWalls()
	bids, asks := fakeBook(nil, nil)
	c := e.buildWallCoin("AAA", "binance", bids, asks, time.Unix(1_700_000_000, 0))
	e.coins["AAA"] = c
	b, _ := json.Marshal((&Store{walls: e}).Walls(WallQuery{}))
	for _, bad := range []string{`"bids":null`, `"asks":null`, `"okx":null`, `"rows":null`} {
		if strings.Contains(string(b), bad) {
			t.Fatalf("%s in %s", bad, b)
		}
	}
	if b, _ := json.Marshal((&Store{walls: newTestWalls()}).Walls(WallQuery{})); strings.Contains(string(b), "null") {
		t.Fatalf("empty: %s", b)
	}
}

func TestWallHeatSaveLoadRestore(t *testing.T) {
	dir := t.TempDir()
	e := newTestWalls()
	e.statePath = dir + "/w.gob.gz"
	t0 := time.Now().Add(-10 * time.Minute)
	scanAt := func(e *wallsEngine, at time.Time, big bool) {
		var bb map[float64]float64
		if big {
			bb = map[float64]float64{98: 200}
		}
		bids, asks := fakeBook(bb, map[float64]float64{103: 80})
		c := e.buildWallCoin("AAA", "binance", bids, asks, at)
		e.coins["AAA"] = c
		e.trackCoin("AAA", c, at)
		e.recordHeat("AAA", c, at)
		e.lastScan = at
	}
	for i := 0; i < 5; i++ {
		scanAt(e, t0.Add(time.Duration(i)*time.Minute), true)
	}
	if r := e.heat["AAA"]; r == nil || len(r.Cols) != 5 || len(r.Cols[0].Idx) != 2 {
		t.Fatalf("heat %+v", e.heat["AAA"])
	}
	e.saveState()

	// 重啟:載回,兩道牆標 Restored;重啟後買牆還在(接著算)、賣牆沒了(標 restart)
	e2 := newTestWalls()
	e2.statePath = e.statePath
	e2.loadState(time.Now())
	if len(e2.track) != 2 || len(e2.heat["AAA"].Cols) != 5 {
		t.Fatalf("restore: track %d heat %d", len(e2.track), len(e2.heat["AAA"].Cols))
	}
	first := t0
	bids, asks := fakeBook(map[float64]float64{98: 200}, nil)
	now := time.Now()
	c := e2.buildWallCoin("AAA", "binance", bids, asks, now)
	e2.trackCoin("AAA", c, now)
	if len(e2.hist) != 1 || e2.hist[0].Side != "ask" || e2.hist[0].End != "restart" {
		t.Fatalf("hist %+v", e2.hist)
	}
	for _, tr := range e2.track {
		if tr.Restored || !tr.First.Equal(first) {
			t.Fatalf("bid wall should continue from before restart: %+v", tr)
		}
	}
	// 卡片:這個幣的掛單分佈 + 熱力圖
	e2.coins["AAA"] = c
	e2.lastScan = now
	r := (&Store{walls: e2}).WallCards([]string{"aaa", "AAA", "BBB"}, WallQuery{Range: 5, Mult: 5}, time.Hour)
	if len(r.Cards) != 2 || !r.Cards[0].Ready || r.Cards[1].Ready || len(r.Cards[0].Heat) != 5 {
		t.Fatalf("cards %+v", r.Cards)
	}
	walls := 0
	for _, lv := range r.Cards[0].Levels {
		if lv.Wall {
			walls++
			if lv.Px != 98 || lv.AgeS < 590 {
				t.Fatalf("wall level %+v", lv)
			}
		}
	}
	if walls != 1 {
		t.Fatalf("walls %d", walls)
	}
	if b, _ := json.Marshal(r); strings.Contains(string(b), "null") {
		t.Fatalf("null in %s", b)
	}
}

// 分塊存檔:超過一塊的回看紀錄要全部讀回、順序不變;舊版(整包一塊)的存檔也要讀得到。
func TestWallStateChunksAndOldFormat(t *testing.T) {
	now := time.Now()
	var hist []*wallTrack
	for i := 0; i < 4500; i++ {
		hist = append(hist, &wallTrack{Coin: "AAA", Side: "bid", Idx: int64(i), Last: now, End: "pulled"})
	}
	heat := map[string]*heatRing{}
	for _, c := range []string{"AAA", "BBB", "CCC"} {
		heat[c] = &heatRing{Step: 0.1, Cols: []heatCol{{T: now.Unix(), Mid: 1, Idx: []int32{5}, USD: []float32{9}}}}
	}
	head := wallState{SavedAt: now, Steps: map[string]float64{"AAA": 0.1}, Tracks: []*wallTrack{{Coin: "AAA", Side: "ask", Idx: 7}}}
	check := func(path string) {
		t.Helper()
		st, err := readWallState(path)
		if err != nil || !st.SavedAt.Equal(now) || st.Steps["AAA"] != 0.1 || len(st.Tracks) != 1 || len(st.Hist) != 4500 ||
			st.Hist[4499].Idx != 4499 || len(st.Heat) != 3 || st.Heat["CCC"].Cols[0].USD[0] != 9 {
			t.Fatalf("err %v hist %d heat %d tracks %d", err, len(st.Hist), len(st.Heat), len(st.Tracks))
		}
	}
	dir := t.TempDir()
	if err := writeWallState(dir+"/new", head, hist, heat); err != nil {
		t.Fatal(err)
	}
	check(dir + "/new")
	old := head
	old.Hist, old.Heat = hist, heat
	if err := writeWallState(dir+"/old", old, nil, nil); err != nil { // 舊格式 = 只有一塊
		t.Fatal(err)
	}
	check(dir + "/old")
}
