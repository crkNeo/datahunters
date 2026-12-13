<!--
  掛單牆(管理員資訊頁)。後端 walls.go / walls_cards.go。
  選最多 6 個幣(成交額前 200),每個幣一張圖表卡(2 × 3):左邊熱力圖、右邊現在的掛單分佈。
  GET /api/walls/coins → [{coin, rank, ready}]
  GET /api/walls/cards?coins=&range=&mult=&min_usd=&min_age=&win=
    → { started, depth{...}, last_scan, queue{coin: 前面還有幾個}, cards[{coin, rank, ready, src, mid, step, median,
        bid_cov, ask_cov, bid_usd, ask_usd, levels[{p, px, usd, side, wall, mult, age_s}], heat[{t, mid, c[[p, usd]]}],
        ends[{t, px, side, usd, status}]}] }
  設定與選的幣存在瀏覽器(localStorage)。
-->
<script setup>
import { ref, reactive, computed, watch, onMounted, onUnmounted } from 'vue'
import { authFetch } from '../lib/api'
import { fmtPrice } from '../lib/format'
import WallChart from './WallChart.vue'

const emit = defineEmits(['coin'])
const MAX = 6

const OPTS = {
  range: [[1, '±1%'], [2, '±2%'], [3, '±3%'], [5, '±5%'], [10, '±10%']],
  win: [['30m', '30 分', 1800], ['1h', '1 小時', 3600], ['2h', '2 小時', 7200], ['4h', '4 小時', 14400]],
  mult: [[2, '2 倍'], [3, '3 倍'], [5, '5 倍'], [10, '10 倍'], [20, '20 倍']],
  min_usd: [[0, '不限'], [10000, '1 萬'], [50000, '5 萬'], [100000, '10 萬'], [500000, '50 萬'], [1000000, '100 萬']],
  min_age: [[0, '不限'], [60, '1 分鐘'], [300, '5 分鐘'], [1800, '30 分鐘'], [3600, '1 小時']],
  refresh: [[5, '5 秒'], [10, '10 秒'], [30, '30 秒']],
}
const DEF = { range: 3, win: '1h', mult: 5, min_usd: 50000, min_age: 0, refresh: 10, coins: null }
const KEY = 'walls_cfg_v2'
function loadCfg() {
  try { return { ...DEF, ...JSON.parse(localStorage.getItem(KEY) || '{}') } } catch (e) { return { ...DEF } }
}
const cfg = reactive(loadCfg())
watch(cfg, () => { try { localStorage.setItem(KEY, JSON.stringify(cfg)) } catch (e) { /* 無痕模式 */ } }, { deep: true })
const winSec = computed(() => (OPTS.win.find((o) => o[0] === cfg.win) || OPTS.win[1])[2])

// 幣清單(下拉選單)
const coinList = ref([])
async function loadCoins() {
  try {
    const r = await authFetch('/api/walls/coins')
    if (!r.ok) return
    coinList.value = (await r.json()) || []
    if (!cfg.coins && coinList.value.length) cfg.coins = coinList.value.slice(0, MAX).map((c) => c.coin)
  } catch (e) { /* 次要 */ }
}
const selected = computed(() => cfg.coins || [])
const pickOpen = ref(false)
const search = ref('')
const shown = computed(() => {
  const q = search.value.trim().toUpperCase()
  return coinList.value.filter((c) => !q || c.coin.includes(q))
})
function toggle(coin) {
  const cur = [...selected.value]
  const i = cur.indexOf(coin)
  if (i >= 0) cur.splice(i, 1)
  else if (cur.length < MAX) cur.push(coin)
  cfg.coins = cur
}
function onDocClick(e) {
  if (pickOpen.value && !e.target.closest('.picker')) pickOpen.value = false
}

// 卡片資料
const data = ref(null)
const err = ref('')
async function load() {
  if (!selected.value.length) { data.value = { cards: [] }; return }
  const p = new URLSearchParams({ coins: selected.value.join(','), range: cfg.range, mult: cfg.mult, min_usd: cfg.min_usd, min_age: cfg.min_age, win: cfg.win })
  try {
    const r = await authFetch('/api/walls/cards?' + p)
    if (!r.ok) { err.value = '讀取失敗(' + r.status + ')'; return }
    data.value = await r.json()
    err.value = ''
  } catch (e) { err.value = '讀取失敗' }
}
const cards = computed(() => {
  const m = {}
  for (const c of (data.value && data.value.cards) || []) m[c.coin] = { ...c, levels: c.levels || [], heat: c.heat || [], ends: c.ends || [] }
  return selected.value.map((coin) => m[coin] || { coin, ready: false, levels: [], heat: [], ends: [] })
})
const nowSec = computed(() => (data.value && data.value.last_scan ? Math.floor(data.value.last_scan / 1000) : 0))

let timer = null, coinTimer = null
function restart() {
  clearInterval(timer)
  timer = setInterval(load, cfg.refresh * 1000)
}
watch(() => [cfg.range, cfg.mult, cfg.min_usd, cfg.min_age, cfg.win, selected.value.join(',')], load)
watch(() => cfg.refresh, restart)
onMounted(async () => {
  await loadCoins()
  load()
  restart()
  coinTimer = setInterval(loadCoins, 5 * 60 * 1000)
  document.addEventListener('click', onDocClick)
})
onUnmounted(() => { clearInterval(timer); clearInterval(coinTimer); document.removeEventListener('click', onDocClick) })

const depth = computed(() => (data.value && data.value.depth) || null)
const health = computed(() => {
  const d = depth.value
  if (!data.value || !data.value.started) return { cls: 'warn', txt: '連線中…' }
  if (!d || d.coins === 0) return { cls: 'warn', txt: '等幣池資料(開機後約 1～2 分鐘)' }
  if (!d.receiving) return { cls: 'bad', txt: d.last_msg_s < 0 ? '幣安 WebSocket 連上了但一直沒收到訂單簿推送' : `幣安 WebSocket 已經 ${Math.round(d.last_msg_s)} 秒沒有推送` }
  if (d.ready < d.coins) return { cls: 'warn', txt: `同步中 ${d.ready} / ${d.coins}(你選的幣會優先同步)` }
  return { cls: 'ok', txt: `連線正常 · ${d.ready} 個幣即時更新` }
})
function waitTxt(c) {
  const q = data.value && data.value.queue ? data.value.queue[c.coin] : undefined
  if (q === undefined) return '訂單簿同步中…'
  return q === 0 ? '下一個就同步(約 10 秒)' : `同步排隊中:前面還有 ${q} 個幣(約 ${Math.ceil((q + 1) / 8)} 分鐘)`
}

function usd(n) {
  const a = Math.abs(n)
  if (a >= 1e9) return '$' + (n / 1e9).toFixed(2) + 'B'
  if (a >= 1e6) return '$' + (n / 1e6).toFixed(1) + 'M'
  if (a >= 1e3) return '$' + (n / 1e3).toFixed(0) + 'K'
  return '$' + (n || 0).toFixed(0)
}
function bigWall(c, side) {
  let best = null
  for (const l of c.levels) if (l.side === side && l.wall && (!best || l.usd > best.usd)) best = l
  return best
}
const bidPct = (c) => { const t = (c.bid_usd || 0) + (c.ask_usd || 0); return t > 0 ? Math.round((c.bid_usd / t) * 100) : 50 }
</script>

<template>
  <section class="wb">
    <div class="mk-head">
      <h2>掛單牆<span class="help" tabindex="0">?<span class="help-pop">成交額前 200 名的幣，訂單簿上特別大的限價單在哪裡。資料是幣安期貨的公開訂單簿（即時推送），幣安看不遠的幣（多半是 BTC、ETH）改用 OKX 的訂單簿。<br><br><b>左邊熱力圖</b>：橫軸是時間、縱軸是價格，越亮代表那個價位掛的單越大（只畫比附近中位數大 2 倍以上的）。一條亮帶一直延續 = 那道牆一直掛著；亮帶突然斷掉、價格又沒碰到 = 撤單（黃色 ×）；價格碰到才消失 = 被吃掉（藍色 ●）。白線是價格。<br><br><b>右邊</b>：現在每一段價位的掛單金額，綠色是買單、紅色是賣單，亮色是符合你設定的「牆」，旁邊標金額和已經掛多久。<br><br>斜線區域 = 訂單簿看不到的範圍。限價買單不等於多單，掛單也隨時可以撤，只能當參考。</span></span></h2>
      <span class="hl" :class="health.cls"><i></i>{{ health.txt }}</span>
    </div>

    <!-- 選幣 + 主要設定 -->
    <div class="selbar">
      <div class="picker">
        <button class="pbtn" @click.stop="pickOpen = !pickOpen">選幣 <b>{{ selected.length }} / {{ MAX }}</b> ▾</button>
        <div v-if="pickOpen" class="pmenu" @click.stop>
          <input v-model="search" class="psearch" placeholder="搜尋幣種" />
          <div class="plist">
            <label v-for="c in shown" :key="c.coin" class="pitem" :class="{ off: !selected.includes(c.coin) && selected.length >= MAX }">
              <input type="checkbox" :checked="selected.includes(c.coin)" :disabled="!selected.includes(c.coin) && selected.length >= MAX" @change="toggle(c.coin)" />
              <span class="prank">{{ c.rank }}</span><span class="pcoin">{{ c.coin }}</span>
              <span v-if="!c.ready" class="pwait">同步中</span>
            </label>
            <div v-if="!shown.length" class="pempty">{{ coinList.length ? '找不到' : '幣清單載入中…' }}</div>
          </div>
          <div class="pfoot">最多同時 {{ MAX }} 個 · <a href="#" @click.prevent="cfg.coins = []">全部取消</a></div>
        </div>
      </div>
      <span v-for="c in selected" :key="c" class="chipx">{{ c }}<i @click="toggle(c)">×</i></span>
    </div>

    <div class="ctl">
      <div class="timefilter"><span class="tf-label">價格範圍</span><button v-for="o in OPTS.range" :key="o[0]" :class="{ on: cfg.range === o[0] }" @click="cfg.range = o[0]">{{ o[1] }}</button></div>
      <div class="timefilter"><span class="tf-label">熱力圖時間</span><button v-for="o in OPTS.win" :key="o[0]" :class="{ on: cfg.win === o[0] }" @click="cfg.win = o[0]">{{ o[1] }}</button></div>
      <details class="more">
        <summary>牆的條件(幾倍、金額、掛多久)與更新頻率</summary>
        <div class="timefilter"><span class="tf-label" title="這一段的掛單金額是附近各段中位數的幾倍">幾倍才算牆</span><button v-for="o in OPTS.mult" :key="o[0]" :class="{ on: cfg.mult === o[0] }" @click="cfg.mult = o[0]">{{ o[1] }}</button></div>
        <div class="timefilter"><span class="tf-label">最低金額</span><button v-for="o in OPTS.min_usd" :key="o[0]" :class="{ on: cfg.min_usd === o[0] }" @click="cfg.min_usd = o[0]">{{ o[1] }}</button></div>
        <div class="timefilter"><span class="tf-label">至少掛多久</span><button v-for="o in OPTS.min_age" :key="o[0]" :class="{ on: cfg.min_age === o[0] }" @click="cfg.min_age = o[0]">{{ o[1] }}</button></div>
        <div class="timefilter"><span class="tf-label">畫面更新</span><button v-for="o in OPTS.refresh" :key="o[0]" :class="{ on: cfg.refresh === o[0] }" @click="cfg.refresh = o[0]">{{ o[1] }}</button></div>
      </details>
    </div>

    <div class="legend">
      <span><i class="lg-heat"></i>淡 → 亮 = 掛單越大</span>
      <span><i class="lg-line"></i>價格</span>
      <span><i class="lg-bid"></i>買單</span>
      <span><i class="lg-ask"></i>賣單</span>
      <span><b class="lg-x">×</b>撤掉</span>
      <span><b class="lg-o">●</b>被吃掉</span>
      <span v-if="err" class="bad">{{ err }}</span>
    </div>

    <div v-if="!selected.length" class="empty">按「選幣」挑最多 {{ MAX }} 個幣</div>
    <div class="grid6">
      <div v-for="c in cards" :key="c.coin" class="card">
        <div class="chead">
          <a href="#" class="ccoin" @click.prevent="emit('coin', c.coin)">{{ c.coin }}</a>
          <span v-if="c.rank" class="crank">#{{ c.rank }}</span>
          <span v-if="c.src === 'okx'" class="csrc" title="這個幣用 OKX 的訂單簿(幣安看不夠遠)">OKX</span>
          <span class="cpx">{{ c.ready ? fmtPrice(c.mid) : '' }}</span>
          <i class="cx" title="移除" @click="toggle(c.coin)">×</i>
        </div>
        <WallChart v-if="c.ready" :card="c" :range="cfg.range" :win-sec="winSec" :now-sec="nowSec" />
        <div v-else class="cwait">{{ waitTxt(c) }}</div>
        <div v-if="c.ready" class="cfoot">
          <div class="fbar" :title="'範圍內買單 ' + usd(c.bid_usd) + ' / 賣單 ' + usd(c.ask_usd)">
            <i class="fb" :style="{ width: bidPct(c) + '%' }"></i><i class="fa"></i>
            <span class="fl">買 {{ bidPct(c) }}%</span><span class="fr">賣 {{ 100 - bidPct(c) }}%</span>
          </div>
          <div class="fw">
            <span v-if="bigWall(c, 'bid')" class="long">最大買牆 {{ fmtPrice(bigWall(c, 'bid').px) }} · {{ usd(bigWall(c, 'bid').usd) }}</span>
            <span v-else class="dim">範圍內沒有買牆</span>
            <span v-if="bigWall(c, 'ask')" class="short">最大賣牆 {{ fmtPrice(bigWall(c, 'ask').px) }} · {{ usd(bigWall(c, 'ask').usd) }}</span>
            <span v-else class="dim">範圍內沒有賣牆</span>
          </div>
        </div>
      </div>
    </div>
    <p class="note">回看紀錄、還在的牆、熱力圖每 2 分鐘存檔一次，重啟後會接回來（重啟前 15 分鐘內存的才會接著算「掛多久」）。重啟期間沒有資料，熱力圖會有一段空白。</p>
  </section>
</template>

<style scoped>
.mk-head { display: flex; align-items: center; justify-content: space-between; flex-wrap: wrap; gap: 8px; }
.hl { font-size: 12.5px; color: #9aa0aa; display: inline-flex; align-items: center; gap: 6px; }
.hl i { width: 8px; height: 8px; border-radius: 50%; background: #e0b341; }
.hl.ok i { background: #2ec26b; } .hl.bad i { background: #ff5c5c; } .hl.bad { color: #ff8a8a; }
.bad { color: #ff5c5c; }
.dim { color: #5c616b; }
.selbar { display: flex; align-items: center; gap: 6px; flex-wrap: wrap; margin: 10px 0 8px; }
.picker { position: relative; }
.pbtn { background: #1b2942; border: 1px solid #5b8def; color: #cfe0ff; border-radius: 8px; padding: 6px 12px; cursor: pointer; font-size: 13px; }
.pmenu { position: absolute; z-index: 20; top: calc(100% + 4px); left: 0; width: 260px; background: #12151b; border: 1px solid #2a2e36; border-radius: 10px; box-shadow: 0 10px 30px rgba(0,0,0,.5); padding: 8px; }
.psearch { width: 100%; box-sizing: border-box; background: #0b0d10; border: 1px solid #2a2e36; color: #e6e8eb; border-radius: 6px; padding: 6px 8px; font-size: 13px; margin-bottom: 6px; }
.plist { max-height: 320px; overflow-y: auto; }
.pitem { display: flex; align-items: center; gap: 8px; padding: 5px 4px; border-radius: 6px; cursor: pointer; font-size: 13px; }
.pitem:hover { background: #1a1e26; }
.pitem.off { opacity: .4; cursor: not-allowed; }
.prank { width: 28px; color: #5c616b; font-size: 11px; text-align: right; }
.pcoin { flex: 1; font-weight: 600; }
.pwait { font-size: 10.5px; color: #e0b341; }
.pempty { padding: 10px; color: #5c616b; text-align: center; font-size: 12px; }
.pfoot { border-top: 1px solid #23262d; margin-top: 6px; padding-top: 6px; font-size: 11.5px; color: #8b909a; }
.chipx { background: #16181d; border: 1px solid #2a2e36; border-radius: 14px; padding: 3px 4px 3px 10px; font-size: 12.5px; display: inline-flex; align-items: center; gap: 4px; }
.chipx i { font-style: normal; cursor: pointer; color: #8b909a; padding: 0 5px; }
.chipx i:hover { color: #ff5c5c; }
.ctl { display: flex; flex-direction: column; gap: 4px; }
.ctl .timefilter { margin: 0; flex-wrap: wrap; }
.more summary { cursor: pointer; color: #8b909a; font-size: 12.5px; margin: 4px 0; }
.more .timefilter { margin: 4px 0; }
.legend { display: flex; flex-wrap: wrap; gap: 14px; font-size: 12px; color: #9aa0aa; margin: 10px 0; align-items: center; }
.legend span { display: inline-flex; align-items: center; gap: 5px; }
.lg-heat { width: 46px; height: 8px; border-radius: 2px; background: linear-gradient(90deg, rgb(40,20,70), rgb(130,30,110), rgb(230,90,40), rgb(250,200,60), rgb(255,250,220)); }
.lg-line { width: 18px; height: 2px; background: #fff; }
.lg-bid { width: 14px; height: 8px; background: #2ee07a; }
.lg-ask { width: 14px; height: 8px; background: #ff5c5c; }
.lg-x { color: #ffd24a; } .lg-o { color: #5fd0ff; }
.grid6 { display: grid; grid-template-columns: repeat(3, minmax(0, 1fr)); gap: 12px; }
@media (max-width: 1200px) { .grid6 { grid-template-columns: repeat(2, minmax(0, 1fr)); } }
@media (max-width: 720px) { .grid6 { grid-template-columns: 1fr; } }
.card { background: #12151b; border: 1px solid #23262d; border-radius: 10px; padding: 8px; min-width: 0; }
.chead { display: flex; align-items: center; gap: 6px; margin-bottom: 6px; }
.ccoin { font-weight: 700; font-size: 15px; color: #e6e8eb; text-decoration: none; }
.crank { font-size: 11px; color: #5c616b; }
.csrc { font-size: 10px; padding: 0 4px; border-radius: 4px; background: #23262d; color: #9aa0aa; }
.cpx { margin-left: auto; font-family: var(--f-mono); font-size: 13px; }
.cx { font-style: normal; cursor: pointer; color: #5c616b; padding: 0 4px; }
.cx:hover { color: #ff5c5c; }
.cwait { height: 300px; display: flex; align-items: center; justify-content: center; color: #8b909a; font-size: 13px; background: #0d0f14; border-radius: 6px; text-align: center; padding: 0 12px; }
.cfoot { margin-top: 6px; font-size: 12px; }
.fbar { position: relative; display: flex; height: 16px; border-radius: 4px; overflow: hidden; background: rgba(255,92,92,.35); }
.fb { display: block; height: 100%; background: rgba(46,194,107,.45); }
.fl, .fr { position: absolute; top: 0; line-height: 16px; font-size: 11px; }
.fl { left: 6px; color: #b9f5cf; } .fr { right: 6px; color: #ffc4c4; }
.fw { display: flex; justify-content: space-between; gap: 8px; flex-wrap: wrap; margin-top: 5px; }
.empty { padding: 30px; text-align: center; color: #8b909a; }
.note { font-size: 11.5px; color: #5c616b; margin-top: 12px; }
</style>
