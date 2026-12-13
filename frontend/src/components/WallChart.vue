<!--
  掛單牆的單一幣圖表(canvas):
    左邊 = 熱力圖(橫軸時間、縱軸價格,越亮 = 那個價位掛的單越大),白線 = 價格,× = 牆被撤掉、● = 牆被吃掉
    右邊 = 現在的掛單分佈(每 0.1% 一段的掛單金額,綠 = 買單、紅 = 賣單,亮色 = 符合設定的牆)
  props.card 來自 /api/walls/cards 的一張卡。
-->
<script setup>
import { ref, watch, onMounted, onUnmounted } from 'vue'

const props = defineProps({
  card: { type: Object, required: true },
  range: { type: Number, default: 5 },
  winSec: { type: Number, default: 3600 },
  nowSec: { type: Number, default: 0 },
})

const wrap = ref(null)
const cv = ref(null)
const tip = ref(null) // { x, y, lines[] }
let W = 0, H = 0
let geo = null // 給滑鼠查詢用

// 熱力圖顏色:倍數 2 → 暗紫,10 → 橘,30+ → 亮黃白
const STOPS = [[0, [40, 20, 70]], [0.35, [130, 30, 110]], [0.6, [230, 90, 40]], [0.85, [250, 200, 60]], [1, [255, 250, 220]]]
function heatColor(f) {
  f = Math.max(0, Math.min(1, f))
  for (let i = 1; i < STOPS.length; i++) {
    if (f <= STOPS[i][0]) {
      const [a, ca] = STOPS[i - 1], [b, cb] = STOPS[i]
      const k = (f - a) / (b - a)
      return `rgb(${ca.map((v, j) => Math.round(v + (cb[j] - v) * k)).join(',')})`
    }
  }
  return 'rgb(255,250,220)'
}
const multFrac = (m) => (m <= 2 ? 0 : Math.log(m / 2) / Math.log(15)) // 2 倍 → 0、30 倍 → 1

function usd(n) {
  const a = Math.abs(n)
  if (a >= 1e9) return '$' + (n / 1e9).toFixed(2) + 'B'
  if (a >= 1e6) return '$' + (n / 1e6).toFixed(a >= 1e7 ? 0 : 1) + 'M'
  if (a >= 1e3) return '$' + (n / 1e3).toFixed(0) + 'K'
  return '$' + n.toFixed(0)
}
function px(n) {
  if (n >= 1000) return n.toLocaleString('en-US', { maximumFractionDigits: 1 })
  if (n >= 1) return n.toFixed(n >= 100 ? 2 : 4)
  return n.toPrecision(4)
}
function age(s) {
  if (s == null || s < 0) return '—'
  if (s < 60) return s + '秒'
  if (s < 3600) return Math.floor(s / 60) + '分'
  return Math.floor(s / 3600) + '時' + (Math.floor((s % 3600) / 60) ? Math.floor((s % 3600) / 60) + '分' : '')
}
function hhmm(t) {
  return new Date(t * 1000).toLocaleTimeString('zh-TW', { timeZone: 'Asia/Taipei', hour: '2-digit', minute: '2-digit', hour12: false })
}

function draw() {
  const c = cv.value, el = wrap.value
  if (!c || !el) return
  W = el.clientWidth
  H = el.clientHeight
  const dpr = window.devicePixelRatio || 1
  c.width = W * dpr
  c.height = H * dpr
  c.style.width = W + 'px'
  c.style.height = H + 'px'
  const g = c.getContext('2d')
  g.setTransform(dpr, 0, 0, dpr, 0, 0)
  g.clearRect(0, 0, W, H)
  const card = props.card
  if (!card.ready || !card.mid) { geo = null; return }

  const axisW = 58
  const heatW = Math.round((W - axisW) * 0.62)
  const depthX = heatW + 6
  const depthW = W - axisW - depthX - 2
  const mid = card.mid
  const lo = mid * (1 - props.range / 100), hi = mid * (1 + props.range / 100)
  const y = (p) => H - ((p - lo) / (hi - lo)) * H
  const now = props.nowSec || Math.floor(Date.now() / 1000)
  const t0 = now - props.winSec
  const x = (t) => ((t - t0) / props.winSec) * heatW
  geo = { heatW, depthX, depthW, axisW, lo, hi, t0, y, x }

  // 背景
  g.fillStyle = '#0d0f14'
  g.fillRect(0, 0, W - axisW, H)

  // 看不到的區域(訂單簿沒涵蓋)打斜線
  const shade = (pa, pb) => {
    const ya = y(pa), yb = y(pb)
    g.save()
    g.beginPath(); g.rect(0, Math.min(ya, yb), W - axisW, Math.abs(yb - ya)); g.clip()
    g.strokeStyle = '#1f232b'; g.lineWidth = 1
    for (let i = -H; i < W; i += 8) { g.beginPath(); g.moveTo(i, H); g.lineTo(i + H, 0); g.stroke() }
    g.restore()
  }
  const covLo = mid * (1 - card.bid_cov / 100), covHi = mid * (1 + card.ask_cov / 100)
  if (covLo > lo) shade(lo, covLo)
  if (covHi < hi) shade(covHi, hi)

  // 熱力圖
  const med = card.median || 1
  const colW = Math.max(1, (60 / props.winSec) * heatW + 0.5)
  const step = card.step || mid * 0.001
  const cellH = Math.max(1, (step / (hi - lo)) * H)
  for (const col of card.heat) {
    if (col.t < t0) continue
    const cx = x(col.t) - colW
    for (const [p, u] of col.c) {
      if (p + step < lo || p > hi) continue
      g.fillStyle = heatColor(multFrac(u / med))
      g.fillRect(cx, y(p + step), colW, cellH)
    }
  }
  // 價格線
  g.strokeStyle = 'rgba(255,255,255,.9)'; g.lineWidth = 1.4
  g.beginPath()
  let started = false
  for (const col of card.heat) {
    if (col.t < t0) continue
    const X = x(col.t), Y = y(col.mid)
    if (!started) { g.moveTo(X, Y); started = true } else g.lineTo(X, Y)
  }
  if (started) { g.lineTo(heatW, y(mid)); g.stroke() }
  // 牆結束的記號
  for (const e of card.ends) {
    if (e.t < t0 || e.px < lo || e.px > hi) continue
    const X = x(e.t), Y = y(e.px)
    if (e.status === 'pulled') {
      g.strokeStyle = '#ffd24a'; g.lineWidth = 2
      g.beginPath(); g.moveTo(X - 4, Y - 4); g.lineTo(X + 4, Y + 4); g.moveTo(X + 4, Y - 4); g.lineTo(X - 4, Y + 4); g.stroke()
    } else {
      g.fillStyle = '#5fd0ff'; g.beginPath(); g.arc(X, Y, 3.5, 0, Math.PI * 2); g.fill()
    }
  }
  if (!card.heat.length) {
    g.fillStyle = '#5c616b'; g.font = '12px sans-serif'; g.textAlign = 'center'
    g.fillText('熱力圖累積中(每分鐘一欄)', heatW / 2, H / 2 - 10)
    g.textAlign = 'left'
  }
  // 分隔線
  g.fillStyle = '#1a1d24'; g.fillRect(heatW + 2, 0, 2, H)

  // 右邊:現在的掛單分佈
  const levels = card.levels.filter((l) => l.p + step >= lo && l.p <= hi)
  const maxU = Math.max(1, ...levels.map((l) => l.usd))
  for (const l of levels) {
    const len = Math.max(1, (l.usd / maxU) * depthW)
    const bid = l.side === 'bid'
    g.fillStyle = l.wall ? (bid ? '#2ee07a' : '#ff5c5c') : (bid ? 'rgba(46,194,107,.35)' : 'rgba(255,92,92,.35)')
    g.fillRect(depthX, y(l.p + step), len, Math.max(1, cellH - (cellH > 3 ? 1 : 0)))
  }
  // 牆的標籤(只標最大的幾道,避免擠在一起)
  const walls = levels.filter((l) => l.wall).sort((a, b) => b.usd - a.usd).slice(0, 6)
  const used = []
  g.font = '11px ui-monospace, monospace'
  for (const l of walls) {
    const Y = y(l.px || l.p)
    if (used.some((u) => Math.abs(u - Y) < 13)) continue
    used.push(Y)
    const txt = usd(l.usd) + (l.age_s >= 0 ? ' ' + age(l.age_s) : '')
    const len = Math.max(1, (l.usd / maxU) * depthW)
    const tw = g.measureText(txt).width
    let tx = depthX + len + 4
    if (tx + tw > depthX + depthW) tx = depthX + 2
    g.fillStyle = 'rgba(13,15,20,.75)'; g.fillRect(tx - 2, Y - 7, tw + 4, 13)
    g.fillStyle = l.side === 'bid' ? '#7dffb0' : '#ff9a9a'
    g.fillText(txt, tx, Y + 4)
  }

  // 現價虛線
  g.setLineDash([4, 3]); g.strokeStyle = '#e6e8eb'; g.lineWidth = 1
  g.beginPath(); g.moveTo(0, y(mid)); g.lineTo(W - axisW, y(mid)); g.stroke(); g.setLineDash([])

  // 右側價格刻度
  g.fillStyle = '#0b0d10'; g.fillRect(W - axisW, 0, axisW, H)
  g.font = '10.5px ui-monospace, monospace'; g.fillStyle = '#8b909a'
  for (let i = 0; i <= 4; i++) {
    const p = lo + ((hi - lo) * i) / 4
    const Y = y(p)
    g.fillText(px(p), W - axisW + 4, Math.min(H - 3, Math.max(10, Y + 4)))
  }
  const my = y(mid)
  g.fillStyle = '#e6e8eb'; g.fillRect(W - axisW, my - 8, axisW, 16)
  g.fillStyle = '#0b0d10'; g.fillText(px(mid), W - axisW + 4, my + 4)
  // 時間刻度
  g.fillStyle = '#5c616b'; g.font = '10px sans-serif'
  g.fillText(hhmm(t0), 3, H - 4)
  g.textAlign = 'right'; g.fillText(hhmm(now), heatW - 3, H - 4); g.textAlign = 'left'
}

function onMove(ev) {
  if (!geo) { tip.value = null; return }
  const r = cv.value.getBoundingClientRect()
  const mx = ev.clientX - r.left, my = ev.clientY - r.top
  const { heatW, depthX, lo, hi, t0 } = geo
  const price = lo + ((H - my) / H) * (hi - lo)
  const card = props.card
  const step = card.step || card.mid * 0.001
  const lines = []
  if (mx <= heatW) {
    const t = t0 + (mx / heatW) * props.winSec
    let best = null
    for (const col of card.heat) if (!best || Math.abs(col.t - t) < Math.abs(best.t - t)) best = col
    lines.push(hhmm(t) + ' · ' + px(price))
    if (best && Math.abs(best.t - t) < 120) {
      const cell = best.c.find(([p]) => price >= p && price < p + step)
      lines.push(cell ? '掛單 ' + usd(cell[1]) + '(' + (cell[1] / (card.median || 1)).toFixed(1) + ' 倍)' : '沒有大掛單')
      lines.push('當時價格 ' + px(best.mid))
    }
  } else if (mx >= depthX) {
    const l = card.levels.find((v) => price >= v.p && price < v.p + step)
    lines.push(px(price) + '(' + ((price / card.mid - 1) * 100).toFixed(2) + '%)')
    if (l) {
      lines.push((l.side === 'bid' ? '買單 ' : '賣單 ') + usd(l.usd) + ' · ' + l.mult.toFixed(1) + ' 倍')
      if (l.age_s >= 0) lines.push('已掛 ' + age(l.age_s))
    } else lines.push('這一段沒有掛單')
  }
  tip.value = lines.length ? { x: Math.min(mx + 12, W - 150), y: Math.max(my - 10, 0), lines } : null
}

let ro = null
onMounted(() => {
  draw()
  ro = new ResizeObserver(draw)
  ro.observe(wrap.value)
})
onUnmounted(() => ro && ro.disconnect())
watch(() => [props.card, props.range, props.winSec, props.nowSec], draw, { deep: false })
</script>

<template>
  <div ref="wrap" class="wc" @mousemove="onMove" @mouseleave="tip = null">
    <canvas ref="cv"></canvas>
    <div v-if="tip" class="tip" :style="{ left: tip.x + 'px', top: tip.y + 'px' }">
      <div v-for="(l, i) in tip.lines" :key="i">{{ l }}</div>
    </div>
  </div>
</template>

<style scoped>
.wc { position: relative; width: 100%; height: 300px; }
canvas { display: block; }
.tip { position: absolute; pointer-events: none; background: rgba(12, 14, 18, .94); border: 1px solid #2a2e36; border-radius: 6px; padding: 5px 8px; font-size: 12px; line-height: 1.5; color: #e6e8eb; white-space: nowrap; z-index: 2; }
</style>
