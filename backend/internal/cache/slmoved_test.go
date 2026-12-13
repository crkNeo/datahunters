package cache

import (
	"testing"
	"time"

	"datahunter/internal/exchange"
)

// 2026-12-07 太陽 BTC 的情況:這根 1h 一開盤先掃到保本價以下,之後才碰 TP1 移保本;
// 收盤補檢查不能拿整根的最低價把它判成保本出場。下一根真的跌破保本才出。
func TestBackstopIgnoresLowBeforeStopMoved(t *testing.T) {
	s := &Store{}
	b := &microBook{name: "pulsarv12", tf: "1h", barSec: 3600, expiry: 100, plan: tpPulsarV3}
	barMs := int64(3600_000)
	bar0 := time.Now().UTC().Truncate(time.Hour).Add(-3 * time.Hour).UnixMilli() // 進場那根之後的第一根
	tr := &PaperTrade{ID: "x", Coin: "BTC", Dir: "long", Entry: 100, SL: 95, TP: 125, TP1: 105, TP2: 110,
		Status: "open", OpenTime: time.UnixMilli(bar0).UTC()}
	b.trades = []*PaperTrade{tr}
	plan, beOn := s.tpFor(b.strat(), b.plan)
	if plan == nil {
		t.Fatal("test setup: pulsarv12 should be split mode")
	}
	// 盤中(這根 K 中段):碰 TP1 → 停損移保本
	stepTP(tr, 105.2, plan, beOn, time.UnixMilli(bar0+35*60_000))
	if tr.Legs != 1 || tr.SL <= tr.Entry {
		t.Fatalf("TP1 should move the stop to break-even: %+v", tr)
	}
	cs := make([]exchange.Candle, 45)
	for i := range cs {
		cs[i] = exchange.Candle{Ts: bar0 - int64(44-i)*barMs, Open: 100, High: 101, Low: 99.5, Close: 100}
	}
	// 收盤:這根最低 99.8(開盤那一下,在移保本之前)< 保本 100.05,收在 103
	cs[44] = exchange.Candle{Ts: bar0, Open: 100, High: 105.5, Low: 99.8, Close: 103}
	s.microRun(b, "BTC", cs, time.UnixMilli(bar0+barMs))
	if tr.Status != "open" {
		t.Fatalf("low before the stop moved must not trigger the break-even stop: %+v", tr)
	}
	// 下一根真的跌破保本 → 出場
	cs = append(cs[1:], exchange.Candle{Ts: bar0 + barMs, Open: 103, High: 103.5, Low: 99.9, Close: 100.5})
	s.microRun(b, "BTC", cs, time.UnixMilli(bar0+2*barMs))
	if tr.Status != "closed" || tr.Outcome != slOutcome(tr) || tr.Cur != tr.SL {
		t.Fatalf("next bar below break-even should close at the stop: %+v", tr)
	}
}

func TestSlCheckableAt(t *testing.T) {
	tr := &PaperTrade{}
	if !slCheckableAt(tr, 1000) {
		t.Fatal("never moved → checkable")
	}
	tr.SLMovedMs = 1500
	if slCheckableAt(tr, 1000) || !slCheckableAt(tr, 2000) {
		t.Fatal("moved during the bar → skip; next bar → check")
	}
}
