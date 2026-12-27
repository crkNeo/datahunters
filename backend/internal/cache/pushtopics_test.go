package cache

import "testing"

// topicOn: explicit choice wins; otherwise the topic's default (currently all on).
func TestTopicOnDefaults(t *testing.T) {
	cases := []struct {
		prefs map[string]bool
		key   string
		want  bool
	}{
		{nil, "msg:news", true},                                   // default-on, no choice
		{nil, "msg:whales", true},                                 // default-on, no choice
		{nil, "msg:polyscout", true},                              // default-on, no choice
		{map[string]bool{"msg:whales": false}, "msg:whales", false}, // opted out
		{map[string]bool{"msg:news": false}, "msg:news", false},     // opted out
	}
	for _, c := range cases {
		if got := topicOn(c.prefs, c.key); got != c.want {
			t.Errorf("topicOn(%v,%q)=%v want %v", c.prefs, c.key, got, c.want)
		}
	}
}

// stratTopic maps book names (incl. per-timeframe orderblock) to their topic keys.
func TestStratTopic(t *testing.T) {
	for book, want := range map[string]string{
		"main":            "strat:paper",
		"conv":            "strat:conv",
		"orderblockv2":    "strat:orderblockv2",
		"orderblockv2_4h": "strat:orderblockv2_4h",
	} {
		if got := stratTopic(book); got != want {
			t.Errorf("stratTopic(%q)=%q want %q", book, got, want)
		}
	}
}

// A user only sees topics their role can reach; the two orderblock timeframes are
// distinct toggles; an unknown topic fails closed (admin).
func TestPushTopicVisibilityByRole(t *testing.T) {
	s := newTabStore() // defaults: sr=vip, polyscout=admin, news/whales=public, orderblock=admin
	has := func(list []PushTopic, key string) bool {
		for _, p := range list {
			if p.Key == key {
				return true
			}
		}
		return false
	}
	member := s.PushTopicsFor("member", "")
	if !has(member, "msg:news") {
		t.Error("member should see public topic msg:news")
	}
	if has(member, "msg:sr") {
		t.Error("member must NOT see vip topic msg:sr")
	}
	if has(member, "msg:polyscout") {
		t.Error("member must NOT see admin topic msg:polyscout")
	}
	admin := s.PushTopicsFor("admin", "")
	if !has(admin, "strat:orderblockv2") || !has(admin, "strat:orderblockv2_4h") {
		t.Error("admin should see both 太陽 (orderblockv2) timeframes as separate topics")
	}
	if s.topicMinRole("msg:does-not-exist") != "admin" {
		t.Error("unknown topic must fail closed to admin")
	}
}

// booksForTF narrows a multi-timeframe strategy to the requested timeframe.
func TestBooksForTF(t *testing.T) {
	if got := booksForTF("orderblockv2", "4h"); len(got) != 1 || got[0] != "orderblockv2_4h" {
		t.Errorf("booksForTF(orderblockv2,4h)=%v want [orderblockv2_4h]", got)
	}
	if got := booksForTF("orderblockv2", ""); len(got) != 2 {
		t.Errorf("booksForTF(orderblockv2,\"\")=%v want both", got)
	}
	if got := booksForTF("conv", "1h"); len(got) != 1 || got[0] != "conv" {
		t.Errorf("booksForTF(conv,1h)=%v want [conv] (single-tf ignores filter)", got)
	}
}

// 已停用的策略不推播、推播設定也不列;清單要跟各書的 retired 旗標一致。
func TestRetiredBooksArePushSilent(t *testing.T) {
	s := newTabStore()
	eng := func() *hourEngine { return &hourEngine{} }
	s.donchianBook, s.dcEng = s.newDonchianBook(), eng()
	s.donchianV2Book, s.dcEng2 = s.newDonchianV2Book(), eng()
	s.donchianV3Book, s.dcEng3 = s.newDonchianV3Book(), eng()
	s.donchianV4Book, s.dcEng4 = s.newDonchianV4Book(), eng()
	s.donchianV5Book, s.dcEng5 = s.newDonchianV5Book(), eng()
	s.donchianV6Book, s.dcEng6 = s.newDonchianV6Book(), eng()
	s.donchianV7Book, s.dcEng7 = s.newDonchianV7Book(), eng()
	s.donchianV8Book, s.dcEng8 = s.newDonchianV8Book(), eng()
	s.donchianV9Book, s.dcEng9 = s.newDonchianV9Book(), eng()
	s.donchianV10Book, s.dcEng10 = s.newDonchianV10Book(), eng()
	s.volBrkBook, s.vbEng = s.newVolBrkBook(), eng()
	s.volBrkV2Book, s.vbEng2 = s.newVolBrkV2Book(), eng()

	listed := map[string]bool{}
	for _, p := range s.PushTopicsFor("admin", "") {
		listed[p.Key] = true
	}
	retired := map[string]bool{}
	check := func(book string, r bool) {
		if r {
			retired[book] = true
		}
		if topic := stratTopic(book); topicRetired(topic) != r || listed[topic] == r {
			t.Errorf("%s: retired=%v 但 topicRetired=%v、推播設定列出=%v", book, r, topicRetired(topic), listed[topic])
		}
	}
	for _, r := range s.dcRunners() {
		check(r.b.name, r.retired)
	}
	for _, r := range s.vbRunners() {
		check(r.b.name, r.retired)
	}
	if len(retired) != len(retiredBooks) {
		t.Errorf("retiredBooks %v 跟實際停用的 %v 對不上", retiredBooks, retired)
	}
	if topicRetired("msg:news") || topicRetired("strat:pulsarv12") {
		t.Error("沒停用的不能被靜音")
	}
}
