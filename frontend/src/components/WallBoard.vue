<!--
  掛單牆(管理員資訊頁)。後端 walls.go:成交額前 200 幣的訂單簿(幣安期貨 WebSocket,看不遠的幣用 OKX 補)。
  GET /api/walls?range=&mult=&min_usd=&min_age=&top=&n=&sort=&coin=
    → { started, depth{coins,ready,conns,conns_up,queue,last_msg_s,snap_ok,snap_fail,resyncs,receiving},
        okx[], okx_err, last_scan, universe, rows[{coin,rank,src,mid,bid_cov,ask_cov,bid_usd,ask_usd,median,
        bids[{px,lo,hi,usd,mult,dist,age_s,max_usd}], asks[...], biggest, near}] }
  GET /api/walls/history?coin=&window=1h|4h|24h&mult=&min_usd=&min_age=
    → [{coin,side,px,lo,hi,first,last,dur_s,max_usd,max_mult,status: live|filled|pulled|stopped}]
  設定都存在瀏覽器(localStorage),切換即時生效。
-->
<script setup>
import { ref, reactive, computed, watch, onMounted, onUnmounted } from 'vue'
import { authFetch } from '../lib/api'
import { fmtPrice } from '../lib/format'

const emit = defineEmits(['coin'])

const OPTS = {
  range: [[1, '±1%'], [2, '±2%'], [3, '±3%'], [5, '±5%'], [10, '±10%']],
  mult: [[2, '2 倍'], [3, '3 倍'], [5, '5 倍'], [10, '10 倍'], [20, '20 倍']],
  min_usd: [[0, '不限'], [10000, '1 萬'], [50000, '5 萬'], [100000, '10 萬'], [500000, '50 萬'], [1000000, '100 萬']],
  min_age: [[0, '不限'], [60, '1 分鐘'], [300, '5 分鐘'], [1800, '30 分鐘'], [3600, '1 小時']],
  top: [[1, '1 道'], [3, '3 道'], [5, '5 道']],
  n: [[50, '前 50'], [100, '前 100'], [200, '前 200']],
  sort: [['size', '牆的大小'], ['near', '離現價多近']],
  refresh: [[5, '5 秒'], [30, '30 秒'], [60, '1 分鐘']],
  win: [['1h', '1 小時'], ['4h', '4 小時'], ['24h', '24 小時']],
}
const DEF = { range: 5, mult: 5, min_usd: 50000, min_age: 0, top: 3, n: 200, sort: 'size', refresh: 30, win: '4h', coin: '' }
const KEY = 'walls_cfg_v1'
function loadCfg() {
  try {
    const v = JSON.parse(localStorage.getItem(KEY) || '{}')
    return { ...DEF, ...v }
  } catch (e) { return { ...DEF } }
}
const cfg = reactive(loadCfg())
watch(cfg, () => { try { localStorage.setItem(KEY, JSON.stringify(cfg)) } catch (e) { /* 無痕模式 */ } }, { deep: true })

const data = ref(null)
const err = ref('')
async function load() {
  const p = new URLSearchParams({ range: cfg.range, mult: cfg.mult, min_usd: cfg.min_usd, min_age: cfg.min_age, top: cfg.top, n: cfg.n, sort: cfg.sort, coin: cfg.coin })
  try {
    const r = await authFetch('/api/walls?' + p)
    if (!r.ok) { err.value = '讀取失敗(' + r.status + ')'; return }
    data.value = await r.json()
    err.value = ''
  } catch (e) { err.value = '讀取失敗' }
}

// 回看:點某個幣看它的;或看全部幣
const histCoin = ref(null) // null = 不開;'' = 全部幣
const hist = ref([])
async function loadHist() {
  if (histCoin.value === null) return
  const p = new URLSearchParams({ coin: histCoin.value, window: cfg.win, mult: cfg.mult, min_usd: cfg.min_usd, min_age: cfg.min_age })
  try {
    const r = await authFetch('/api/walls/history?' + p)
    if (r.ok) hist.value = (await r.json()) || []
  } catch (e) { /* 次要 */ }
}
function openHist(coin) {
  histCoin.value = histCoin.value === coin ? null : coin
  hist.value = []
  loadHist()
}

let timer = null
function restart() {
  clearInterval(timer)
  timer = setInterval(() => { load(); loadHist() }, cfg.refresh * 1000)
}
let coinT = null
watch(() => [cfg.range, cfg.mult, cfg.min_usd, cfg.min_age, cfg.top, cfg.n, cfg.sort], () => { load(); loadHist() })
watch(() => cfg.coin, () => { clearTimeout(coinT); coinT = setTimeout(load, 400) })
watch(() => cfg.win, loadHist)
watch(() => cfg.refresh, restart)
onMounted(() => { load(); restart() })
onUnmounted(() => { clearInterval(timer); clearTimeout(coinT) })

// 後端舊版沒有牆時 bids / asks 會是 null,這裡一律補成空陣列
const rows = computed(() => ((data.value && data.value.rows) || []).map((r) => ({ ...r, bids: r.bids || [], asks: r.asks || [] })))
const withWalls = computed(() => rows.value.filter((r) => r.near >= 0).length)
const depth = computed(() => (data.value && data.value.depth) || null)
const health = computed(() => {
  const d = depth.value
  if (!data.value || !data.value.started) return { cls: 'bad', txt: '掛單牆還沒啟動(後端沒有連到交易所)' }
  if (!d || d.coins === 0) return { cls: 'warn', txt: '等幣池資料(開機後約 1～2 分鐘)' }
  if (!d.receiving) return { cls: 'bad', txt: d.last_msg_s < 0 ? '幣安 WebSocket 連上了但一直沒收到訂單簿推送' : `幣安 WebSocket 已經 ${Math.round(d.last_msg_s)} 秒沒有推送` }
  if (d.ready < d.coins) return { cls: 'warn', txt: `同步中:${d.ready} / ${d.coins} 個幣的訂單簿好了(每分鐘補 8 個,全部約 ${Math.ceil((d.coins - d.ready) / 8)} 分鐘)` }
  return { cls: 'ok', txt: `正常:${d.ready} / ${d.coins} 個幣即時更新中` }
})

function usd(n) {
  const a = Math.abs(n)
  if (a >= 1e9) return '$' + (n / 1e9).toFixed(2) + 'B'
  if (a >= 1e6) return '$' + (n / 1e6).toFixed(2) + 'M'
  if (a >= 1e3) return '$' + (n / 1e3).toFixed(0) + 'K'
  return '$' + n.toFixed(0)
}
function age(s) {
  if (s == null || s < 0) return '—'
  if (s < 60) return s + ' 秒'
  if (s < 3600) return Math.floor(s / 60) + ' 分'
  const h = Math.floor(s / 3600), m = Math.floor((s % 3600) / 60)
  return h + ' 時' + (m ? ' ' + m + ' 分' : '')
}
function tw(ms, withDate) {
  if (!ms) return '—'
  const o = { timeZone: 'Asia/Taipei', hour: '2-digit', minute: '2-digit', hour12: false }
  if (withDate) Object.assign(o, { month: '2-digit', day: '2-digit' })
  return new Date(ms).toLocaleString('zh-TW', o)
}
const STATUS = { live: ['還在', 'live'], filled: ['價格打到後消失', 'filled'], pulled: ['價格沒到就撤掉', 'pulled'], stopped: ['停止追蹤', 'stopped'] }
const covShort = (r) => Math.min(r.bid_cov, r.ask_cov) < cfg.range
function imb(r) {
  const t = r.bid_usd + r.ask_usd
  return t > 0 ? Math.round((r.bid_usd / t) * 100) : 50
}
</script>

<template>
  <section class="wb">
    <div class="mk-head">
      <h2>掛單牆<span class="help" tabindex="0">?<span class="help-pop">成交額前 200 名的幣，<b>此刻</b>訂單簿上特別大的限價單。資料是幣安期貨的公開訂單簿（WebSocket 即時推送），幣安看不遠的幣（多半是 BTC、ETH）改用 OKX 的訂單簿補。<br><br>每個幣把價格切成約 0.1% 一段，<b>一道牆</b> = 這一段的掛單金額 ≥ 附近各段中位數的 N 倍，而且 ≥ 最低金額。<br><br><b>掛多久</b>：從開始出現到現在一直都在的時間（短暫抽掉 30 秒內又掛回不算中斷）。掛很久沒撤的比較可信；剛出現、價格靠近就消失的多半是假單。<br><br>限價買單不等於多單：可能是要開多，也可能是空單要平倉。掛單隨時可以撤，只能當參考。</span></span></h2>
      <span class="mk-count" v-if="data && data.last_scan">更新 {{ tw(data.last_scan) }}（台北）· {{ rows.length }} 個幣，{{ withWalls }} 個有牆</span>
    </div>

    <div class="health" :class="health.cls">
      <b>{{ health.cls === 'ok' ? '●' : '▲' }}</b> {{ health.txt }}
      <span v-if="depth" class="tsmall"> · 連線 {{ depth.conns_up }}/{{ depth.conns }} · 快照 {{ depth.snap_ok }} 成功 / {{ depth.snap_fail }} 失敗 · 重抓 {{ depth.resyncs }} 次</span>
      <span v-if="data && data.okx && data.okx.length" class="tsmall"> · 用 OKX 補深度：{{ data.okx.join('、') }}</span>
      <span v-if="data && data.okx_err" class="tsmall bad"> · OKX 抓不到：{{ data.okx_err }}</span>
      <span v-if="err" class="bad"> · {{ err }}</span>
    </div>

    <div class="ctl">
      <div class="timefilter"><span class="tf-label">價格範圍</span><button v-for="o in OPTS.range" :key="o[0]" :class="{ on: cfg.range === o[0] }" @click="cfg.range = o[0]">{{ o[1] }}</button></div>
      <div class="timefilter"><span class="tf-label" title="這一段的掛單金額是附近各段中位數的幾倍">幾倍才算牆</span><button v-for="o in OPTS.mult" :key="o[0]" :class="{ on: cfg.mult === o[0] }" @click="cfg.mult = o[0]">{{ o[1] }}</button></div>
      <div class="timefilter"><span class="tf-label">最低金額</span><button v-for="o in OPTS.min_usd" :key="o[0]" :class="{ on: cfg.min_usd === o[0] }" @click="cfg.min_usd = o[0]">{{ o[1] }}</button></div>
      <div class="timefilter"><span class="tf-label">至少掛多久</span><button v-for="o in OPTS.min_age" :key="o[0]" :class="{ on: cfg.min_age === o[0] }" @click="cfg.min_age = o[0]">{{ o[1] }}</button></div>
      <div class="timefilter"><span class="tf-label">每邊顯示</span><button v-for="o in OPTS.top" :key="o[0]" :class="{ on: cfg.top === o[0] }" @click="cfg.top = o[0]">{{ o[1] }}</button>
        <span class="tf-label sp">幣</span><button v-for="o in OPTS.n" :key="o[0]" :class="{ on: cfg.n === o[0] }" @click="cfg.n = o[0]">{{ o[1] }}</button></div>
      <div class="timefilter"><span class="tf-label">排序</span><button v-for="o in OPTS.sort" :key="o[0]" :class="{ on: cfg.sort === o[0] }" @click="cfg.sort = o[0]">{{ o[1] }}</button>
        <span class="tf-label sp">畫面更新</span><button v-for="o in OPTS.refresh" :key="o[0]" :class="{ on: cfg.refresh === o[0] }" @click="cfg.refresh = o[0]">{{ o[1] }}</button></div>
      <div class="timefilter"><span class="tf-label">只看</span><input v-model.trim="cfg.coin" class="cin" placeholder="例如 BTC,ETH(空白 = 全部)" />
        <button class="sp" :class="{ on: histCoin === '' }" @click="openHist('')">全部幣的回看</button></div>
    </div>

    <!-- 回看 -->
    <div v-if="histCoin !== null" class="hist">
      <div class="hhead">
        <b>{{ histCoin || '全部幣' }} 的回看</b>
        <span class="timefilter inl"><button v-for="o in OPTS.win" :key="o[0]" :class="{ on: cfg.win === o[0] }" @click="cfg.win = o[0]">{{ o[1] }}</button></span>
        <span class="tsmall">只有上線之後的紀錄;重啟會清空。套用上面的倍數、金額、掛多久門檻。{{ histCoin ? '新的在前' : '金額大的在前,最多 300 筆' }}</span>
        <button class="x" @click="histCoin = null">關閉</button>
      </div>
      <div class="tblwrap">
        <table class="grid">
          <thead><tr><th v-if="!histCoin">幣</th><th>方向</th><th class="r">價位</th><th>開始</th><th>結束</th><th class="r">掛多久</th><th class="r">最大金額</th><th class="r">最大倍數</th><th>結果</th></tr></thead>
          <tbody>
            <tr v-for="(h, i) in hist" :key="i">
              <td v-if="!histCoin" class="coin">{{ h.coin }}</td>
              <td :class="h.side === 'bid' ? 'long' : 'short'">{{ h.side === 'bid' ? '買牆' : '賣牆' }}</td>
              <td class="r">{{ fmtPrice(h.px) }}</td>
              <td class="tsmall">{{ tw(h.first, true) }}</td>
              <td class="tsmall">{{ h.status === 'live' ? '—' : tw(h.last, true) }}</td>
              <td class="r">{{ age(h.dur_s) }}</td>
              <td class="r">{{ usd(h.max_usd) }}</td>
              <td class="r tsmall">{{ h.max_mult.toFixed(1) }}×</td>
              <td><span class="st" :class="(STATUS[h.status] || ['', ''])[1]">{{ (STATUS[h.status] || [h.status])[0] }}</span></td>
            </tr>
            <tr v-if="!hist.length"><td colspan="9" class="tsmall empty">這段時間沒有符合條件的牆</td></tr>
          </tbody>
        </table>
      </div>
    </div>

    <div class="tblwrap">
      <table class="grid wt">
        <thead><tr>
          <th>#</th><th>幣</th><th class="r">現價</th>
          <th title="訂單簿實際看得到現價下方 / 上方幾 %;紅色 = 比你選的範圍窄">看得到</th>
          <th>買牆(由近到遠)</th><th>賣牆(由近到遠)</th>
          <th class="r" title="範圍內所有買單 / 賣單加總;% = 買單佔比">範圍內買 / 賣</th>
        </tr></thead>
        <tbody>
          <tr v-for="r in rows" :key="r.coin" class="clickable" :class="{ sel: histCoin === r.coin, nowall: r.near < 0 }" @click="openHist(r.coin)">
            <td class="tsmall">{{ r.rank }}</td>
            <td class="coin"><a href="#" @click.stop.prevent="emit('coin', r.coin)">{{ r.coin }}</a><span v-if="r.src === 'okx'" class="src" title="這個幣用 OKX 的訂單簿">OKX</span></td>
            <td class="r">{{ fmtPrice(r.mid) }}</td>
            <td class="tsmall" :class="{ bad: covShort(r) }">−{{ r.bid_cov.toFixed(1) }}% / +{{ r.ask_cov.toFixed(1) }}%</td>
            <td>
              <div v-for="w in r.bids" :key="w.lo" class="w long">
                <b>{{ fmtPrice(w.px) }}</b> <span class="amt">{{ usd(w.usd) }}</span>
                <span class="tsmall">−{{ w.dist.toFixed(2) }}% · {{ w.mult.toFixed(1) }}× · 掛 {{ age(w.age_s) }}</span>
              </div>
              <span v-if="!r.bids.length" class="tsmall dim">—</span>
            </td>
            <td>
              <div v-for="w in r.asks" :key="w.lo" class="w short">
                <b>{{ fmtPrice(w.px) }}</b> <span class="amt">{{ usd(w.usd) }}</span>
                <span class="tsmall">+{{ w.dist.toFixed(2) }}% · {{ w.mult.toFixed(1) }}× · 掛 {{ age(w.age_s) }}</span>
              </div>
              <span v-if="!r.asks.length" class="tsmall dim">—</span>
            </td>
            <td class="r tsmall">{{ usd(r.bid_usd) }} / {{ usd(r.ask_usd) }}<br><span :class="imb(r) >= 50 ? 'long' : 'short'">買 {{ imb(r) }}%</span></td>
          </tr>
          <tr v-if="data && !rows.length"><td colspan="7" class="tsmall empty">還沒有資料(訂單簿同步中,或沒有符合的幣)</td></tr>
        </tbody>
      </table>
    </div>
  </section>
</template>

<style scoped>
.health { margin: 8px 0 10px; padding: 8px 12px; border-radius: 8px; font-size: 13px; background: #16181d; border: 1px solid #23262d; }
.health.ok b { color: #2ec26b; }
.health.warn { border-color: #5a4a1a; } .health.warn b { color: #e0b341; }
.health.bad { border-color: #5a2323; } .health.bad b { color: #ff5c5c; }
.bad { color: #ff5c5c; }
.ctl { display: flex; flex-direction: column; gap: 4px; margin-bottom: 10px; }
.ctl .timefilter { margin: 0; flex-wrap: wrap; }
.sp { margin-left: 14px; }
.cin { background: #0f1115; border: 1px solid #2a2e36; color: #e6e8eb; border-radius: 6px; padding: 4px 8px; font-size: 13px; width: 220px; max-width: 100%; }
.wt td { vertical-align: top; }
.w { white-space: nowrap; line-height: 1.6; }
.w b { font-weight: 700; }
.w .amt { font-family: var(--f-mono); margin: 0 4px; }
.w.long b, .w.long .amt { color: #2ec26b; }
.w.short b, .w.short .amt { color: #ff5c5c; }
.dim { color: #5c616b; }
tr.nowall td { opacity: .6; }
tr.sel td { background: #161c27; }
.src { margin-left: 4px; font-size: 10px; padding: 0 4px; border-radius: 4px; background: #23262d; color: #9aa0aa; }
.hist { margin: 0 0 14px; padding: 10px; background: #12151b; border: 1px solid #23262d; border-radius: 10px; }
.hhead { display: flex; align-items: center; gap: 10px; flex-wrap: wrap; margin-bottom: 6px; }
.timefilter.inl { margin: 0; display: inline-flex; }
.x { margin-left: auto; background: none; border: 1px solid #2a2e36; color: #9aa0aa; border-radius: 6px; padding: 2px 10px; cursor: pointer; }
.st { font-size: 12px; padding: 1px 6px; border-radius: 4px; background: #23262d; color: #c8cdd6; }
.st.live { background: #13261b; color: #2ec26b; }
.st.filled { background: #1b2942; color: #8fb4ff; }
.st.pulled { background: #2a2410; color: #e0b341; }
.empty { text-align: center; padding: 14px; }
@media (max-width: 720px) {
  .w .tsmall { display: block; white-space: normal; }
  .sp { margin-left: 0; }
}
</style>
