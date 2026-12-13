package exchange

import "testing"

func lv(p, q float64) [2]float64 { return [2]float64{p, q} }

func TestDepthSnapshotAndEvents(t *testing.T) {
	b := &localBook{}
	// 等快照時收到的事件:100~105 很舊、106~110 跨過快照(lastUpdateId=108)、111~112 接著
	b.buf = []depthEvent{
		{First: 100, Final: 105, Prev: 99, Bids: [][2]float64{lv(9, 1)}},
		{First: 106, Final: 110, Prev: 105, Bids: [][2]float64{lv(10, 5)}, Asks: [][2]float64{lv(11, 0)}},
		{First: 111, Final: 112, Prev: 110, Asks: [][2]float64{lv(12, 7)}},
	}
	ok := b.installSnapshot(108, []BookLevel{{10, 1}, {9.5, 2}}, []BookLevel{{11, 3}, {11.5, 4}})
	if !ok || !b.ready || b.first || b.lastU != 112 {
		t.Fatalf("snapshot + buffered events: ok=%v ready=%v first=%v lastU=%d", ok, b.ready, b.first, b.lastU)
	}
	if b.bids[10] != 5 || b.bids[9] != 0 { // 100~105 的舊事件不能套用(9 不該出現)
		t.Fatalf("bids %v", b.bids)
	}
	if _, has := b.asks[11]; has || b.asks[12] != 7 { // 數量 0 = 刪掉
		t.Fatalf("asks %v", b.asks)
	}
	// 接著的事件 pu 對得上 → 套用
	if !b.applyLocked(depthEvent{First: 113, Final: 115, Prev: 112, Bids: [][2]float64{lv(9.8, 3)}}) || b.bids[9.8] != 3 {
		t.Fatal("next event should apply")
	}
	// pu 對不上(漏了 116~120)→ 要重抓
	if b.applyLocked(depthEvent{First: 121, Final: 125, Prev: 120}) {
		t.Fatal("gap must be detected")
	}
}

func TestDepthSnapshotGap(t *testing.T) {
	b := &localBook{buf: []depthEvent{{First: 120, Final: 125, Prev: 119}}} // 快照 108 跟第一個事件之間有缺口
	if b.installSnapshot(108, []BookLevel{{10, 1}}, []BookLevel{{11, 1}}) || b.ready {
		t.Fatal("snapshot older than the first buffered event must be retried")
	}
	// 快照比所有暫存事件都新:先等,下一個跨過快照的事件才開始套
	b2 := &localBook{buf: []depthEvent{{First: 100, Final: 105, Prev: 99}}}
	if !b2.installSnapshot(108, []BookLevel{{10, 1}}, []BookLevel{{11, 1}}) || !b2.first {
		t.Fatal("should wait for the first event that spans the snapshot")
	}
	if !b2.applyLocked(depthEvent{First: 107, Final: 109, Prev: 105, Bids: [][2]float64{lv(10, 9)}}) || b2.first || b2.bids[10] != 9 {
		t.Fatal("first spanning event should apply")
	}
}

func TestParseDepthMsgAndBook(t *testing.T) {
	msg := []byte(`{"stream":"btcusdt@depth@500ms","data":{"e":"depthUpdate","s":"BTCUSDT","U":5,"u":7,"pu":4,"b":[["100.5","2"],["100","0"]],"a":[["101","1.5"]]}}`)
	coin, ev, ok := parseDepthMsg(msg)
	if !ok || coin != "BTC" || ev.First != 5 || ev.Final != 7 || ev.Prev != 4 || len(ev.Bids) != 2 || ev.Asks[0] != lv(101, 1.5) {
		t.Fatalf("parse: %v %v %+v", ok, coin, ev)
	}
	d := NewDepthBooks(nil)
	d.books["BTC"] = &localBook{ready: true, bids: map[float64]float64{99: 1, 100: 2, 98: 3}, asks: map[float64]float64{102: 1, 101: 2}}
	bids, asks, ok := d.Book("BTC")
	if !ok || bids[0].Px != 100 || bids[2].Px != 98 || asks[0].Px != 101 {
		t.Fatalf("book order: %v %v", bids, asks)
	}
	if _, _, ok := d.Book("ETH"); ok {
		t.Fatal("unknown coin")
	}
}

func TestDepthPrune(t *testing.T) {
	b := &localBook{bids: map[float64]float64{99: 1, 50: 1}, asks: map[float64]float64{101: 1, 200: 1}}
	b.pruneLocked()
	if _, ok := b.bids[50]; ok {
		t.Fatal("far bid should be pruned")
	}
	if _, ok := b.asks[200]; ok {
		t.Fatal("far ask should be pruned")
	}
	if b.bids[99] != 1 || b.asks[101] != 1 {
		t.Fatal("near levels kept")
	}
}

func TestDepthBookOnlyWithinSnapshot(t *testing.T) {
	d := NewDepthBooks(nil)
	b := &localBook{}
	d.books["AAA"] = b
	if !b.installSnapshot(10, []BookLevel{{99, 1}, {98, 1}}, []BookLevel{{101, 1}, {102, 1}}) {
		t.Fatal("install")
	}
	// 快照範圍外(97、103)後來才收到變動:不能當成完整資料對外
	if !b.applyLocked(depthEvent{First: 10, Final: 11, Prev: 9, Bids: [][2]float64{lv(97, 50)}, Asks: [][2]float64{lv(103, 50)}}) {
		t.Fatal("apply")
	}
	bids, asks, ok := d.Book("AAA")
	if !ok || len(bids) != 2 || len(asks) != 2 || bids[1].Px != 98 || asks[1].Px != 102 {
		t.Fatalf("book outside snapshot leaked: %v %v", bids, asks)
	}
	// 範圍內的變動照常
	b.applyLocked(depthEvent{First: 12, Final: 12, Prev: 11, Bids: [][2]float64{lv(98.5, 3)}})
	if bids, _, _ := d.Book("AAA"); len(bids) != 3 {
		t.Fatalf("inside snapshot: %v", bids)
	}
}
