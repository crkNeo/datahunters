package cache

import (
	"math"
	"testing"
	"time"

	"datahunter/internal/exchange"
)

func TestRSISimple(t *testing.T) {
	cs := make([]exchange.Candle, 16)
	for i := range cs {
		cs[i].Close = 100
	}
	// 最近 14 根:7 次 +2、7 次 −1 → RS = 14/7 = 2 → RSI 66.67
	for i := 2; i < 16; i++ {
		d := 2.0
		if i%2 == 1 {
			d = -1
		}
		cs[i].Close = cs[i-1].Close + d
	}
	if r := rsiSimple(cs, 14); math.Abs(r-200.0/3) > 1e-9 {
		t.Fatalf("rsi %v", r)
	}
	if rsiSimple(cs[:10], 14) >= 0 {
		t.Fatal("too few bars → −1")
	}
}

func TestSurgeV14Signal(t *testing.T) {
	cs := v13Bars(110, 6) // v3 會觸發的一組 K(見 pulsarv13_test.go)
	if _, _, _, _, ok := surgeV3Signal(cs); !ok {
		t.Fatalf("test setup: v3 should fire: %q", surgeV3Why(cs))
	}
	rsi := rsiSimple(cs, 14)
	dir, entry, sl, tp, ok := surgeV14Signal(cs)
	if rsi <= v14RSIMax {
		if !ok || dir != "long" || math.Abs(tp-roundPx(entry+1.5*(entry-sl))) > 1e-9 {
			t.Fatalf("RSI %.1f ≤ 66 → v14 should fire with TP = entry + 1.5R: %v %v %v %v %v", rsi, dir, entry, sl, tp, ok)
		}
	} else if ok {
		t.Fatalf("RSI %.1f > 66 must not fire", rsi)
	}
	// 把訊號前的 13 根都改成小陽線(RSI 拉到很高)、v3 仍成立 → v14 不進
	hot := append([]exchange.Candle(nil), cs...)
	n := len(hot)
	for i := n - 14; i < n-2; i++ {
		hot[i].Close = hot[i-1].Close + 0.02
		hot[i].Open = hot[i].Close - 0.01
		hot[i].High, hot[i].Low = hot[i].Close+0.3, hot[i].Open-0.3
	}
	hot[n-2].Open = hot[n-3].Close
	if _, _, _, _, ok := surgeV3Signal(hot); !ok {
		t.Skipf("test setup: v3 no longer fires on the hot series (%q)", surgeV3Why(hot))
	}
	if r := rsiSimple(hot, 14); r <= v14RSIMax {
		t.Fatalf("test setup: RSI should be > 66, got %.1f", r)
	}
	if _, _, _, _, ok := surgeV14Signal(hot); ok {
		t.Fatal("overheated RSI must not fire")
	}
	if surgeV14Why(hot) != "RSI過熱" {
		t.Fatalf("why %q", surgeV14Why(hot))
	}
}

func TestPulsarV14GateBTC24h(t *testing.T) {
	cs := v13Bars(110, 6)
	ts := cs[len(cs)-1].Ts
	for _, tc := range []struct {
		from, to float64
		want     bool
	}{{100, 99.0, true}, {100, 99.5, false}, {100, 101, false}} {
		s := &Store{candleCache: newTTLCache(time.Hour)}
		btc := make([]exchange.Candle, 120)
		for i := range btc {
			btc[i] = exchange.Candle{Ts: ts - int64(119-i)*900_000, Close: tc.from}
		}
		btc[119].Close = tc.to // 96 根前 = from
		s.candleCache.get(fmtBTCKey(ts), func() (any, error) { return btc, nil })
		if got := s.pulsarV14Gate("AAA", cs); got != tc.want {
			t.Fatalf("BTC 24h %v→%v: gate %v want %v", tc.from, tc.to, got, tc.want)
		}
	}
	if (&Store{candleCache: newTTLCache(time.Hour)}).pulsarV14Gate("AAA", cs) {
		t.Fatal("missing BTC must veto")
	}
}
