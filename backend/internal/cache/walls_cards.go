package cache

import (
	"compress/gzip"
	"encoding/gob"
	"errors"
	"io"
	"log"
	"maps"
	"math"
	"os"
	"slices"
	"sort"
	"strings"
	"time"
)

// walls_cards.go — 掛單牆的圖表資料(每個幣一張卡:熱力圖 + 現在的掛單分佈)與存檔 / 載回。

// ---------- 熱力圖紀錄 ----------

// recordHeat 記一欄熱力圖。呼叫時持有 e.mu。
func (e *wallsEngine) recordHeat(coin string, c *wallCoin, now time.Time) {
	med := wallMedian(c, wallTrackRange)
	if med <= 0 {
		return
	}
	floor := math.Max(med*wallTrackMult, wallTrackMinUSD)
	col := heatCol{T: now.Unix(), Mid: c.Mid}
	for _, bs := range [][]wallBucket{c.Bids, c.Asks} {
		for _, b := range bs {
			if b.USD >= floor {
				col.Idx = append(col.Idx, int32(b.Idx))
				col.USD = append(col.USD, float32(b.USD))
			}
		}
	}
	r := e.heat[coin]
	if r == nil || math.Abs(r.Step-c.Step) > c.Step*1e-6 {
		r = &heatRing{Step: c.Step}
		e.heat[coin] = r
	}
	r.Cols = append(r.Cols, col)
	cut := now.Add(-wallHeatKeep).Unix()
	i := 0
	for i < len(r.Cols) && r.Cols[i].T < cut {
		i++
	}
	if i > 0 {
		r.Cols = append([]heatCol(nil), r.Cols[i:]...)
	}
}

// ---------- 存檔 / 載回 ----------

type wallState struct {
	SavedAt time.Time
	Steps   map[string]float64
	Tracks  []*wallTrack
	Hist    []*wallTrack
	Heat    map[string]*heatRing
}

func wallStatePath() string {
	if p := os.Getenv("WALLS_STATE_FILE"); p != "" {
		return p
	}
	return "walls_state.gob.gz"
}

// saveState 把回看紀錄、還在的牆、熱力圖存成一個檔(先寫暫存檔再改名,寫到一半當機也不會壞)。
// 鎖內只複製指標 / 切片頭(結束的牆和熱力圖的欄寫入後就不再改),編碼與壓縮在鎖外、分塊直接寫進檔案:
// 整包先編在記憶體裡的話,每 2 分鐘會多吃幾十 MB,小主機會被系統砍掉。
func (e *wallsEngine) saveState() {
	e.mu.Lock()
	head := wallState{SavedAt: time.Now(), Steps: maps.Clone(e.steps)}
	for _, t := range e.track {
		c := *t
		head.Tracks = append(head.Tracks, &c)
	}
	hist := append([]*wallTrack(nil), e.hist...)
	heat := make(map[string]*heatRing, len(e.heat))
	for k, r := range e.heat {
		heat[k] = &heatRing{Step: r.Step, Cols: r.Cols}
	}
	e.mu.Unlock()
	if err := writeWallState(e.statePath, head, hist, heat); err != nil {
		log.Printf("⚠️ 掛單牆存檔失敗:%v", err)
	}
}

// writeWallState:第一塊是 head,後面每塊只帶一部分 Hist 或一個幣的 Heat;讀的時候一塊一塊併回來。
func writeWallState(path string, head wallState, hist []*wallTrack, heat map[string]*heatRing) error {
	tmp := path + ".tmp"
	f, err := os.Create(tmp)
	if err != nil {
		return err
	}
	defer f.Close()
	zw := gzip.NewWriter(f)
	enc := gob.NewEncoder(zw)
	if err := enc.Encode(&head); err != nil {
		return err
	}
	for part := range slices.Chunk(hist, 2000) {
		if err := enc.Encode(&wallState{Hist: part}); err != nil {
			return err
		}
	}
	for coin, r := range heat {
		if err := enc.Encode(&wallState{Heat: map[string]*heatRing{coin: r}}); err != nil {
			return err
		}
	}
	if err := zw.Close(); err != nil {
		return err
	}
	if err := f.Close(); err != nil {
		return err
	}
	return os.Rename(tmp, path)
}

// readWallState 讀回所有分塊(舊版只有一塊,一樣讀得到)。
func readWallState(path string) (wallState, error) {
	st := wallState{Heat: map[string]*heatRing{}}
	f, err := os.Open(path)
	if err != nil {
		return st, err
	}
	defer f.Close()
	zr, err := gzip.NewReader(f)
	if err != nil {
		return st, err
	}
	dec := gob.NewDecoder(zr)
	for first := true; ; first = false {
		var c wallState
		if err := dec.Decode(&c); err == io.EOF && !first {
			return st, nil
		} else if err != nil {
			return st, err
		}
		if first {
			st.SavedAt, st.Steps, st.Tracks = c.SavedAt, c.Steps, c.Tracks
		}
		st.Hist = append(st.Hist, c.Hist...)
		maps.Copy(st.Heat, c.Heat)
	}
}

// loadState 開機時載回存檔。還在的牆:存檔 15 分鐘內才接回(標 Restored,重啟後第一次掃到再確認)。
func (e *wallsEngine) loadState(now time.Time) {
	st, err := readWallState(e.statePath)
	if errors.Is(err, os.ErrNotExist) {
		return
	}
	if err != nil {
		log.Printf("⚠️ 掛單牆存檔讀不了:%v", err)
		return
	}
	for k, v := range st.Steps {
		e.steps[k] = v
	}
	for _, t := range st.Hist {
		if now.Sub(t.Last) <= wallHistKeep {
			e.hist = append(e.hist, t)
		}
	}
	gap := now.Sub(st.SavedAt)
	for _, t := range st.Tracks {
		if gap <= wallRestoreMax {
			t.Restored, t.missAt = true, time.Time{}
			e.track[wallKey(t.Coin, t.Side, t.Idx)] = t
		} else {
			t.End = "restart"
			e.finish(wallKey(t.Coin, t.Side, t.Idx), t)
		}
	}
	sort.SliceStable(e.hist, func(i, j int) bool { return e.hist[i].Last.Before(e.hist[j].Last) })
	cut := now.Add(-wallHeatKeep).Unix()
	for coin, r := range st.Heat {
		var cols []heatCol
		for _, c := range r.Cols {
			if c.T >= cut {
				cols = append(cols, c)
			}
		}
		if len(cols) > 0 {
			e.heat[coin] = &heatRing{Step: r.Step, Cols: cols}
		}
	}
	e.restoreAt = now
	log.Printf("掛單牆:載回存檔(%s 前存的)回看 %d 筆、還在的牆 %d 道、熱力圖 %d 個幣",
		gap.Round(time.Second), len(e.hist), len(e.track), len(e.heat))
}

// ---------- 查詢:幣清單 ----------

type WallCoinOpt struct {
	Coin  string `json:"coin"`
	Rank  int    `json:"rank"`
	Ready bool   `json:"ready"`
}

// WallCoins 回傳目前追蹤的幣(依成交額排序)給下拉選單。
func (s *Store) WallCoins() []WallCoinOpt {
	e := s.walls
	out := []WallCoinOpt{}
	if e == nil {
		return out
	}
	e.mu.Lock()
	univ := append([]string(nil), e.universe...)
	e.mu.Unlock()
	for i, c := range univ {
		out = append(out, WallCoinOpt{Coin: c, Rank: i + 1, Ready: e.depth.Ready(c)})
	}
	return out
}

// ---------- 查詢:卡片 ----------

type WallLevel struct {
	P    float64 `json:"p"`    // 這一段的下緣價
	Px   float64 `json:"px"`   // 這一段裡金額最大的價位
	USD  float64 `json:"usd"`  // 金額
	Side string  `json:"side"` // bid / ask
	Wall bool    `json:"wall"` // 符合你設定的牆
	Mult float64 `json:"mult"`
	AgeS int64   `json:"age_s"` // 掛多久(-1 = 沒在追蹤)
}

type WallHeatCol struct {
	T   int64       `json:"t"`
	Mid float64     `json:"mid"`
	C   [][]float64 `json:"c"` // [分段下緣價, 金額]
}

type WallEnd struct {
	T      int64   `json:"t"` // 結束時間(unix 秒)
	Px     float64 `json:"px"`
	Side   string  `json:"side"`
	USD    float64 `json:"usd"`
	Status string  `json:"status"` // filled / pulled
}

type WallCard struct {
	Coin   string        `json:"coin"`
	Rank   int           `json:"rank"`
	Ready  bool          `json:"ready"` // 訂單簿同步好了
	Src    string        `json:"src"`
	Mid    float64       `json:"mid"`
	Step   float64       `json:"step"`
	Median float64       `json:"median"`
	BidCov float64       `json:"bid_cov"`
	AskCov float64       `json:"ask_cov"`
	BidUSD float64       `json:"bid_usd"`
	AskUSD float64       `json:"ask_usd"`
	Levels []WallLevel   `json:"levels"`
	Heat   []WallHeatCol `json:"heat"`
	Ends   []WallEnd     `json:"ends"`
}

type WallCardsResp struct {
	Started  bool           `json:"started"`
	Depth    any            `json:"depth"`
	LastScan int64          `json:"last_scan"`
	Cards    []WallCard     `json:"cards"`
	Queue    map[string]int `json:"queue"` // 還沒同步好的幣:前面還有幾個(大約等幾分鐘 = 這個數 / 8)
}

// WallCards 回傳指定幣(最多 6 個)的圖表資料。win = 熱力圖看多久。順便把這些幣排到同步佇列最前面。
func (s *Store) WallCards(coins []string, q WallQuery, win time.Duration) WallCardsResp {
	e := s.walls
	resp := WallCardsResp{Cards: []WallCard{}, Queue: map[string]int{}}
	if e == nil {
		return resp
	}
	q.norm()
	if win <= 0 || win > wallHeatKeep {
		win = time.Hour
	}
	var sel []string
	seen := map[string]bool{}
	for _, c := range coins {
		c = strings.ToUpper(strings.TrimSpace(c))
		if c != "" && !seen[c] && len(sel) < 6 {
			sel = append(sel, c)
			seen[c] = true
		}
	}
	e.depth.Prioritize(sel)
	resp.Started, resp.Depth = true, e.depth.Status()
	qpos := e.depth.QueuePos(sel)
	e.mu.Lock()
	defer e.mu.Unlock()
	if !e.lastScan.IsZero() {
		resp.LastScan = e.lastScan.UnixMilli()
	}
	rank := map[string]int{}
	for i, c := range e.universe {
		rank[c] = i + 1
	}
	for _, coin := range sel {
		card := WallCard{Coin: coin, Rank: rank[coin], Levels: []WallLevel{}, Heat: []WallHeatCol{}, Ends: []WallEnd{}}
		if p, ok := qpos[coin]; ok {
			resp.Queue[coin] = p
		}
		if c := e.coins[coin]; c != nil {
			card.Ready, card.Src, card.Mid, card.Step, card.BidCov, card.AskCov = true, c.Src, c.Mid, c.Step, c.BidCov, c.AskCov
			e.fillLevels(&card, coin, c, q)
		}
		if r := e.heat[coin]; r != nil {
			cut := time.Now().Add(-win).Unix()
			if e.lastScan.Unix() > 0 {
				cut = e.lastScan.Add(-win).Unix()
			}
			for _, col := range r.Cols {
				if col.T < cut {
					continue
				}
				hc := WallHeatCol{T: col.T, Mid: col.Mid, C: make([][]float64, len(col.Idx))}
				for i := range col.Idx {
					hc.C[i] = []float64{float64(col.Idx[i]) * r.Step, float64(col.USD[i])}
				}
				card.Heat = append(card.Heat, hc)
			}
			since := time.Unix(cut, 0)
			for _, t := range e.hist {
				if t.Coin == coin && (t.End == "filled" || t.End == "pulled") && !t.Last.Before(since) &&
					t.MaxMult >= q.Mult && t.MaxUSD >= q.MinUSD && int64(t.Last.Sub(t.First).Seconds()) >= int64(q.MinAge) {
					card.Ends = append(card.Ends, WallEnd{T: t.Last.Unix(), Px: t.Px, Side: t.Side, USD: t.MaxUSD, Status: t.End})
				}
			}
		}
		resp.Cards = append(resp.Cards, card)
	}
	return resp
}

// fillLevels 把範圍內的每一段放進卡片,標出符合設定的牆。呼叫時持有 e.mu。
func (e *wallsEngine) fillLevels(card *WallCard, coin string, c *wallCoin, q WallQuery) {
	med := wallMedian(c, q.Range)
	card.Median = med
	for _, side := range []string{"bid", "ask"} {
		bs := c.Bids
		if side == "ask" {
			bs = c.Asks
		}
		for _, b := range bs {
			if bucketDist(b, c.Mid) > q.Range {
				break
			}
			if side == "bid" {
				card.BidUSD += b.USD
			} else {
				card.AskUSD += b.USD
			}
			lv := WallLevel{P: b.Lo, Px: b.TopPx, USD: b.USD, Side: side, AgeS: -1}
			if med > 0 {
				lv.Mult = b.USD / med
			}
			if t := e.track[wallKey(coin, side, b.Idx)]; t != nil {
				lv.AgeS = int64(c.Ts.Sub(t.First).Seconds())
			}
			lv.Wall = med > 0 && lv.Mult >= q.Mult && b.USD >= q.MinUSD && (q.MinAge <= 0 || lv.AgeS >= int64(q.MinAge))
			card.Levels = append(card.Levels, lv)
		}
	}
}
