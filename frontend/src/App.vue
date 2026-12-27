<script setup>
import { ref, onMounted, onUnmounted, computed, watch, provide } from 'vue'
import BattleField from './components/BattleField.vue'
import TabPermissions from './components/admin/TabPermissions.vue'
import StrategySettings from './components/admin/StrategySettings.vue'
import LoginNotice from './components/admin/LoginNotice.vue'
import PushBroadcast from './components/admin/PushBroadcast.vue'
import SiteSettings from './components/admin/SiteSettings.vue'
import UserManagement from './components/admin/UserManagement.vue'
import ReferralRules from './components/admin/ReferralRules.vue'
import { useRoute, useRouter } from 'vue-router'
import { token, setToken, authFetch, setUnauthorizedHandler } from './lib/api'
import { validImage, uploadImage } from './lib/upload'
import { fmtPct, fmtPrice, fmtNum, fundClock, fmtClock, lvlPct, pctOf, outcomeCls, outcomeCN as convOutcome, histSince } from './lib/format'
import { socialInfo, socialSvg } from './lib/social'
import SectorBoard from './components/SectorBoard.vue'
import StrategyBook from './components/StrategyBook.vue'
import PageNav from './components/PageNav.vue'
import FundingBoard from './components/FundingBoard.vue'
import UnlockBoard from './components/UnlockBoard.vue'
import LiquidationBoard from './components/LiquidationBoard.vue'
import EtfBoard from './components/EtfBoard.vue'
import StablecoinBoard from './components/StablecoinBoard.vue'
import EventsBoard from './components/EventsBoard.vue'
import UpbitBoard from './components/UpbitBoard.vue'
import NewsBoard from './components/NewsBoard.vue'
import RobinhoodBoard from './components/RobinhoodBoard.vue'
import WhaleBoard from './components/WhaleBoard.vue'
import PolyscoutBoard from './components/PolyscoutBoard.vue'
import NewsAlphaBoard from './components/NewsAlphaBoard.vue'
import PatternBoard from './components/PatternBoard.vue'
import WallBoard from './components/WallBoard.vue'
import CandleChart from './components/CandleChart.vue'
import { ROUTE_TABS } from './router'

// ---- shared data ----
const home = ref(null)
const board = ref({})
const boardUpdated = ref('')
const error = ref('')
let timer = null

const mainTab = ref('home') // 'home' = 總覽(戰場/大盤方向/推薦/gauge/策略榜);其餘為各分頁
const marketSort = ref('vol') // vol | gainers | losers

// ---- auth (public web build) ----
// token 與 authFetch 已移到 src/lib/api.js(axios 實作),這裡只保留 UI 狀態。
const role = ref('public')
const username = ref('')
const regTime = ref(0) // 帳號註冊時間(ms epoch),顯示在使用者名稱旁
const loginOpen = ref(false)
const sideOpen = ref(false) // optimize:手機側欄抽屜開關
const loginForm = ref({ u: '', p: '' })
const loginErr = ref('')
const status = ref('')
const authReady = ref(false)
const authMsg = ref('')
const authTab = ref('login')
const regForm = ref({ u: '', p: '', uid: '', email: '', exchange: '' })
const regFile = ref(null)
const regErr = ref('')
const regDone = ref('')
const roleRank = { public: 0, member: 1, vip: 2, admin: 3 }
const authed = computed(() => role.value !== 'public' && status.value === 'active')
function can(min) {
  return (roleRank[role.value] || 0) >= (roleRank[min] || 0)
}
function clearAuth(msg) {
  setToken('')
  role.value = 'public'
  status.value = ''
  username.value = ''
  regTime.value = 0
  authMsg.value = msg || ''
}
// 註冊時間顯示:ms epoch → YYYY/MM/DD(0 或無值回空字串)
function fmtRegDate(ms) {
  if (!ms) return ''
  const d = new Date(ms)
  const p = (n) => String(n).padStart(2, '0')
  return `${d.getFullYear()}/${p(d.getMonth() + 1)}/${p(d.getDate())}`
}
// ---- toast prompt ----
const toastMsg = ref('')
const toastType = ref('ok')
let toastTimer = null
function showToast(msg, type = 'ok') {
  toastMsg.value = msg
  toastType.value = type
  clearTimeout(toastTimer)
  toastTimer = setTimeout(() => { toastMsg.value = '' }, 3200)
}
// ---- in-app 確認框 ----
// 取代原生 confirm():手機/PWA webview 常常封鎖或吃掉原生對話框(直接回 false),
// 導致「刪除」「手動出場」這種要按確定的動作點了沒反應。這個是 app 自己畫的彈窗,
// 回傳 Promise<boolean>,用法跟 confirm 幾乎一樣:if (!(await askConfirm(...))) return
const confirmBox = ref(null) // { msg, danger } 或 null(關閉)
let confirmResolve = null
function askConfirm(msg, opts = {}) {
  confirmBox.value = { msg, danger: opts.danger !== false } // 預設當危險操作(紅色)
  return new Promise((resolve) => { confirmResolve = resolve })
}
function closeConfirm(ok) {
  confirmBox.value = null
  if (confirmResolve) { confirmResolve(ok); confirmResolve = null }
}
// 讓子元件(UserManagement / LoginNotice…)也能用同一個確認框
provide('askConfirm', askConfirm)

// ---- account/password input rules (英數/特殊符號) ----
function sanitizeAcct(v) { return v.replace(/[^A-Za-z0-9]/g, '').slice(0, 16) }        // 帳號:只留英數
function sanitizePw(v) { return v.replace(/[^\x21-\x7e]/g, '').slice(0, 16) }          // 密碼:只留可見 ASCII(英數+特殊,無空白/中文)
function validAcct(v) { return /^[A-Za-z0-9]{4,16}$/.test(v) }
function validPw(v) {
  return v.length >= 4 && v.length <= 16 &&
    /[a-z]/.test(v) && /[A-Z]/.test(v) && /[0-9]/.test(v) &&
    /[^A-Za-z0-9]/.test(v) && /^[\x21-\x7e]+$/.test(v)
}
async function loadMe() {
  if (!token.value) {
    clearAuth('')
    authReady.value = true
    return
  }
  try {
    const res = await authFetch('/api/auth/me')
    // /api/auth/me ALWAYS answers 200 with a JSON role (public for an invalid
    // token). So a non-200 here is a transient server/proxy/network hiccup —
    // common right when a PWA/tab returns to the foreground — NOT a real logout.
    // Treat it as a hiccup and keep the current session, or a stray 502 on resume
    // would wipe the role and blank whatever gated tab the user was on.
    if (!res.ok) {
      authReady.value = true
      return
    }
    const d = await res.json()
    if (!d.role || d.role === 'public') {
      // no idle timeout now — public means the account was removed or the
      // signing secret was rotated, so the stored token is no longer valid.
      clearAuth('登入已失效,請重新登入')
      authTab.value = 'login'
    } else if (d.status !== 'active') {
      clearAuth(d.status === 'pending' ? '帳號審核中,請待管理員通過' : '帳號已停用,請聯繫管理員')
      authTab.value = 'login'
    } else {
      role.value = d.role
      status.value = 'active'
      username.value = d.username || ''
      regTime.value = d.created || 0
      authMsg.value = ''
    }
  } catch (e) {
    /* network hiccup: keep current state */
  }
  authReady.value = true
}
// 關閉登入/註冊彈窗並清掉殘留訊息,免得下次打開還看到上次的錯誤
function closeAuthModal() {
  loginOpen.value = false
  loginErr.value = ''
  regErr.value = ''
  regDone.value = ''
}
async function doLogin() {
  loginErr.value = ''
  if (!loginForm.value.u || !loginForm.value.p) {
    loginErr.value = '請輸入帳號與密碼'
    showToast(loginErr.value, 'err')
    return
  }
  try {
    const res = await authFetch('/api/auth/login', {
      method: 'POST',
      headers: { 'Content-Type': 'application/json' },
      body: JSON.stringify({ username: loginForm.value.u, password: loginForm.value.p }),
    })
    if (!res.ok) {
      loginErr.value = (await res.text()).trim() || '帳號或密碼錯誤'
      showToast(loginErr.value, 'err')
      return
    }
    const d = await res.json()
    setToken(d.token)
    role.value = d.role
    status.value = 'active'
    username.value = d.username
    loadMe() // 補上註冊時間等 /api/auth/me 才有的欄位
    authMsg.value = ''
    loginOpen.value = false
    loginForm.value = { u: '', p: '' }
    showToast('登入成功,歡迎回來!', 'ok')
    welcomeOpen.value = true // 使用須知 modal(續用資格 / 加入主畫面 / 訊號提醒)
    loadAll()
    loadNotice().then(maybeShowNotice) // 登入公告彈窗(若有且未關閉過)
  } catch (e) {
    loginErr.value = '登入失敗'
    showToast('登入失敗,請稍後再試', 'err')
  }
}
const welcomeOpen = ref(false)
function onRegFile(e) {
  const f = (e.target.files && e.target.files[0]) || null
  if (f && !validImage(f, (m) => showToast(m, 'err'))) { e.target.value = ''; regFile.value = null; return }
  regFile.value = f
}
async function doRegister() {
  regErr.value = ''
  regDone.value = ''
  if (!validAcct(regForm.value.u)) {
    regErr.value = '帳號需 4–16 碼,僅限英文與數字'
    showToast(regErr.value, 'err')
    return
  }
  if (!validPw(regForm.value.p)) {
    regErr.value = '密碼需 4–16 碼,且同時含大寫、小寫、數字與特殊符號'
    showToast(regErr.value, 'err')
    return
  }
  if (!regForm.value.uid.trim()) {
    regErr.value = '請填寫註冊帳號 UID'
    showToast(regErr.value, 'err')
    return
  }
  if (!/^[^\s@]+@[^\s@]+\.[^\s@]+$/.test(regForm.value.email.trim())) {
    regErr.value = '請填寫有效的 Email'
    showToast(regErr.value, 'err')
    return
  }
  const fd = new FormData()
  fd.append('username', regForm.value.u)
  fd.append('password', regForm.value.p)
  fd.append('uid', regForm.value.uid.trim())
  // Email 存進 notes(備註)欄,後台審核卡看得到 —— 不動後端 schema
  fd.append('exchange', regForm.value.email.trim())
  if (pendingRef.value) fd.append('referralCode', pendingRef.value) // 註冊是唯一的綁定時機
  try {
    const res = await fetch('/api/auth/register', { method: 'POST', body: fd })
    if (!res.ok) {
      regErr.value = (await res.text()).trim() || '註冊失敗'
      showToast(regErr.value, 'err')
      return
    }
    regDone.value = '註冊成功!帳號審核中,待管理員通過後即可登入。'
    showToast('註冊成功!帳號審核中,待管理員通過', 'ok')
    regForm.value = { u: '', p: '', uid: '', email: '', exchange: '' }
    regFile.value = null
    authTab.value = 'login'
  } catch (e) {
    regErr.value = '註冊失敗'
    showToast('註冊失敗,請稍後再試', 'err')
  }
}
function logout() {
  clearAuth('')
  mainTab.value = 'ranking'
}

// ---- 修改密碼(用戶自助)----
const pwModal = ref(false)
const pwForm = ref({ old: '', new1: '', new2: '' })
const pwErr = ref('')
const pwBusy = ref(false)
function openPwModal() {
  pwForm.value = { old: '', new1: '', new2: '' }
  pwErr.value = ''
  pwModal.value = true
}
async function submitPw() {
  if (pwBusy.value) return
  pwErr.value = ''
  if (pwForm.value.new1.length < 6) { pwErr.value = '新密碼至少 6 碼'; return }
  if (pwForm.value.new1 !== pwForm.value.new2) { pwErr.value = '兩次新密碼不一致'; return }
  pwBusy.value = true
  try {
    const res = await authFetch('/api/auth/change-pw', {
      method: 'POST', headers: { 'Content-Type': 'application/json' },
      body: JSON.stringify({ old: pwForm.value.old, new: pwForm.value.new1 }),
    })
    if (res.ok) {
      pwModal.value = false
      showToast('密碼已更新', 'ok')
    } else {
      pwErr.value = (await res.text()).trim() || '更新失敗'
    }
  } catch (e) {
    pwErr.value = '更新失敗,請稍後再試'
  }
  pwBusy.value = false
}
const ranking = ref(null)
async function loadRanking() {
  try {
    const res = await authFetch('/api/ranking')
    if (res.ok) ranking.value = await res.json()
  } catch (e) {
    /* secondary */
  }
}

// ---- admin: user management ----
const users = ref([])
const adminMsg = ref('')
async function loadUsers() {
  if (!can('admin')) return
  try {
    const res = await authFetch('/api/admin/users')
    if (res.ok) users.value = (await res.json()) || []
  } catch (e) {
    /* ignore */
  }
}
const proofView = ref('')

// ---- articles (Feature 3) ----
const articles = ref([])
const articleView = ref(null) // open article detail
const artEdit = ref(null) // admin editor draft (null = closed)
async function loadArticles() {
  try {
    const res = await authFetch('/api/articles')
    if (res.ok) articles.value = (await res.json()) || []
  } catch (e) {
    /* secondary */
  }
}
// 開一份空白草稿。id 必須是 0 —— 後端就是靠 id === 0 判斷要 INSERT 還是 UPDATE。
// tags/blocks 一定要給空陣列:編輯器會直接呼叫 artEdit.tags.join() 和 blocks.push()。
function newArticle() {
  artEdit.value = { id: 0, title: '', cover: '', tags: [], blocks: [], pinned: false }
  articleView.value = null
}
function editArticle(a) { artEdit.value = JSON.parse(JSON.stringify(a)); articleView.value = null }
function addBlock(type) { artEdit.value.blocks.push(type === 'image' ? { type: 'image', image: '' } : { type: 'text', text: '' }) }
function removeBlock(i) { artEdit.value.blocks.splice(i, 1) }
function moveBlock(i, d) {
  const b = artEdit.value.blocks, j = i + d
  if (j < 0 || j >= b.length) return
  ;[b[i], b[j]] = [b[j], b[i]]
}
async function onCoverPick(e) {
  const inp = e.target
  const f = inp.files && inp.files[0]
  // 先把 input 清空:手機相簿常回傳同名檔(image.jpg),不清空的話「再選同一張」
  // 不會觸發 change,使用者就以為換不了圖。清空要在 await 之前抓好 file。
  inp.value = ''
  if (f) {
    const url = await uploadImage(f, 'articles', (m) => showToast(m, 'err'))
    if (url) artEdit.value.cover = url // 上傳失敗回空字串 → 保留原圖,不要清掉
  }
}
async function onBlockImg(e, i) {
  const inp = e.target
  const f = inp.files && inp.files[0]
  inp.value = '' // 同上:允許重選同名檔
  if (f) {
    const url = await uploadImage(f, 'articles', (m) => showToast(m, 'err'))
    if (url) artEdit.value.blocks[i].image = url
  }
}
function setArtTags(v) { artEdit.value.tags = v.split(',').map((t) => t.trim()).filter(Boolean) }
async function saveArticle() {
  if (!artEdit.value.title.trim()) return
  const res = await authFetch('/api/admin/articles', {
    method: 'POST', headers: { 'Content-Type': 'application/json' },
    body: JSON.stringify(artEdit.value),
  })
  if (res.ok) { artEdit.value = null; loadArticles() }
}
async function removeArticle(a) {
  if (!(await askConfirm('確定刪除「' + a.title + '」?'))) return
  const res = await authFetch('/api/admin/articles?id=' + a.id, { method: 'DELETE' })
  if (!res.ok) { showToast((await res.text()).trim() || '刪除失敗', 'err'); return }
  articleView.value = null
  artEdit.value = null // 從編輯器裡刪的話,也要把編輯器關掉
  showToast('已刪除')
  loadArticles()
}
async function togglePin(a) {
  const pin = a.pinned ? 0 : 1
  const res = await authFetch('/api/admin/article-pin?id=' + a.id + '&pin=' + pin, { method: 'POST' })
  if (res.ok) { a.pinned = !a.pinned; loadArticles() }
}

// ---- site config: logo / social / QR (Feature 4) ----
const config = ref({})
const qrHidden = ref(false)
const socialLinks = computed(() => { try { return JSON.parse(config.value.social || '[]') } catch (e) { return [] } })
const logoUrl = computed(() => config.value.logo || '/logo.png')
async function loadConfig() {
  try {
    const res = await authFetch('/api/config')
    if (res.ok) config.value = (await res.json()) || {}
  } catch (e) {
    /* secondary */
  }
}

// ---- login notice popup (公告彈窗) ----
const notice = ref(null)
// ---- 推薦系統 ----
// ⚠️ pendingRef 刻意「只放記憶體」:用戶要求關閉頁面與重新整理都要清除。
// localStorage 跨分頁存活、sessionStorage 撐過重新整理 —— 兩者都不符合,所以用純 ref,
// 並在讀取後把 URL 參數清掉(見 onMounted)。代價:使用者若在註冊前重新整理,推薦歸屬會消失。
const pendingRef = ref('')
const refShow = ref(false)
const refData = ref(null)
const refBusy = ref(false)
const refUrl = computed(() => refData.value && refData.value.code ? location.origin + '/?referralCode=' + refData.value.code : '')
async function loadReferral() {
  try {
    const res = await authFetch('/api/referral')
    if (res.ok) refData.value = await res.json()
  } catch (e) { /* secondary */ }
}
function openReferral() { refShow.value = true; loadReferral(); loadRefRules(); loadVIPStatus() }
// 個人中心(新版頁,取代舊「我的推廣」modal):切到 account 分頁並載入推廣/VIP/規則資料
const accountTab = ref('ref') // ref=推廣中心 / vip=會員資格 / set=帳戶設定
function openAccount() { mainTab.value = 'account'; accountTab.value = 'ref'; loadReferral(); loadRefRules(); loadVIPStatus(); loadPushPrefs() }
// 直接用網址 /account 或重整進來時(未經 openAccount),補載推廣/VIP/規則資料。
// 同時看 role:直連時 auth 尚未解析(role=public),等 role 解析為會員後再載。
watch([mainTab, role], ([t, r]) => {
  if (t === 'account' && r !== 'public' && !refData.value) { loadReferral(); loadRefRules(); loadVIPStatus(); loadPushPrefs() }
})

// ---- 申請 VIP(會員在「我的推廣」內)----
const vipStatus = ref(null)   // { status: 'pending'|'approved'|'rejected'|'' }
const vipShow = ref(false)    // 申請 modal 開關
const vipDeposit = ref(null)  // 入金證明檔
const vipVolume = ref(null)   // 交易量證明檔
const vipBusy = ref(false)
async function loadVIPStatus() {
  if (role.value !== 'member') { vipStatus.value = null; return }
  try {
    const res = await authFetch('/api/vip/status')
    if (res.ok) vipStatus.value = await res.json()
  } catch (e) { /* secondary */ }
}
function onVipFile(e, which) {
  const f = (e.target.files && e.target.files[0]) || null
  if (f && !validImage(f, (m) => showToast(m, 'err'))) { e.target.value = ''; return }
  if (which === 'deposit') vipDeposit.value = f; else vipVolume.value = f
}
async function submitVIP() {
  if (vipBusy.value) return
  if (!vipDeposit.value && !vipVolume.value) { showToast('入金證明或交易量證明,至少上傳一張', 'err'); return }
  vipBusy.value = true
  try {
    const fd = new FormData()
    if (vipDeposit.value) fd.append('deposit', vipDeposit.value)
    if (vipVolume.value) fd.append('volume', vipVolume.value)
    const res = await authFetch('/api/vip/apply', { method: 'POST', body: fd })
    if (res.ok) {
      showToast('已送出 VIP 申請,待管理員審核')
      vipShow.value = false; vipDeposit.value = null; vipVolume.value = null
      await loadVIPStatus()
    } else showToast((await res.text()).trim() || '送出失敗', 'err')
  } catch (e) { showToast('送出失敗', 'err') }
  vipBusy.value = false
}
async function copyText(t) {
  try { await navigator.clipboard.writeText(t); showToast('已複製') }
  catch (e) { showToast('複製失敗,請長按選取', 'err') }
}
// 推廣規則。後端未發佈時回空的,所以 text 是空字串就代表「不要顯示入口」——
// 前端不用另外判斷 published。
const refRules = ref({ title: '', text: '', published: false })
const refRulesShow = ref(false)
// 空行分段;段落內的單一換行由 CSS 的 white-space: pre-line 保留。
const refRuleParas = computed(() => (refRules.value.text || '').split(/\n{2,}/).filter(p => p.trim()))
async function loadRefRules() {
  try {
    const res = await authFetch('/api/referral/rules')
    if (res.ok) refRules.value = await res.json()
  } catch (e) { /* secondary */ }
}

// kind: 'usdt'(30U) 或 'merch'(BITUNIX 周邊)。兩者共用兌換額度,各消耗一次。
async function applyReward(kind = 'usdt') {
  if (refBusy.value) return
  refBusy.value = true
  try {
    const body = new URLSearchParams({ kind })
    const res = await authFetch('/api/referral/apply', { method: 'POST', body })
    if (res.ok) { showToast('已送出申請,待管理員審核'); await loadReferral() }
    else showToast(await res.text(), 'err')
  } catch (e) { showToast('申請失敗', 'err') }
  refBusy.value = false
}

// ---- admin: 推廣管理 ----
const refAdmin = ref(null)
const refOfShow = ref(false)
const refOfData = ref(null)
const refOfUser = ref('')
// 周邊庫存。total 是後台設定的總量,used/left 由後端從申請數算出來(不另存,
// 免得庫存和實際申請對不起來)。
const merchStock = ref({ total: 0, used: 0, left: 0 })
const merchInput = ref(0)
const merchBusy = ref(false)
async function loadMerchStock() {
  try {
    const res = await authFetch('/api/admin/merch-stock')
    if (res.ok) { merchStock.value = await res.json(); merchInput.value = merchStock.value.total }
  } catch (e) { /* secondary */ }
}
async function saveMerchStock() {
  if (merchBusy.value) return
  const n = Number(merchInput.value)
  if (!Number.isInteger(n) || n < 0) { showToast('庫存總量必須是 0 或正整數', 'err'); return }
  merchBusy.value = true
  try {
    const res = await authFetch('/api/admin/merch-stock', { method: 'POST', body: new URLSearchParams({ total: String(n) }) })
    if (res.ok) { merchStock.value = await res.json(); merchInput.value = merchStock.value.total; showToast('庫存已更新') }
    else showToast(await res.text(), 'err')
  } catch (e) { showToast('更新失敗', 'err') }
  merchBusy.value = false
}
async function loadRefAdmin() {
  try {
    const res = await authFetch('/api/admin/referrals')
    if (res.ok) refAdmin.value = await res.json()
  } catch (e) { /* secondary */ }
  await loadMerchStock()
}
// 使用者管理點名字 → 該用戶的推廣名單(全名,不遮罩)
async function openRefOf(u) {
  refOfUser.value = u
  refOfData.value = null
  refOfShow.value = true
  try {
    const res = await authFetch('/api/admin/referral-of?user=' + encodeURIComponent(u))
    if (res.ok) refOfData.value = await res.json()
  } catch (e) { /* secondary */ }
}
async function setRefOK(name, ok) {
  const res = await authFetch('/api/admin/referral-ok', {
    method: 'POST', headers: { 'Content-Type': 'application/json' },
    body: JSON.stringify({ username: name, ok }),
  })
  if (!res.ok) { showToast('更新失敗', 'err'); return }
  showToast(ok ? '已標記合格' : '已改為未達成')
  loadRefAdmin()
  if (refOfShow.value) openRefOf(refOfUser.value)
}
async function approveReward(id) {
  const res = await authFetch('/api/admin/referral-approve', {
    method: 'POST', headers: { 'Content-Type': 'application/json' },
    body: JSON.stringify({ id }),
  })
  if (!res.ok) { showToast('審核失敗', 'err'); return }
  showToast('已通過'); loadRefAdmin()
}

const noticeShow = ref(false)
const noticeDont = ref(false)
async function loadNotice() {
  try {
    const res = await authFetch('/api/notice')
    if (res.ok) notice.value = await res.json()
  } catch (e) {
    /* secondary */
  }
}
function maybeShowNotice() {
  const n = notice.value
  if (!n || !n.active) return
  if (localStorage.getItem('notice_seen') === String(n.ver)) return // dismissed this version
  noticeDont.value = false
  noticeShow.value = true
}
function closeNotice() {
  if (noticeDont.value && notice.value) localStorage.setItem('notice_seen', String(notice.value.ver))
  noticeShow.value = false
}
// open a specific article by id (used by push deep-links → 文章專欄)
async function openArticleById(id) {
  try {
    const res = await authFetch('/api/articles/' + id)
    if (res.ok) { articleView.value = await res.json(); mainTab.value = 'articles' }
  } catch (e) { /* ignore */ }
}

async function loadHome() {
  try {
    const res = await authFetch('/api/home')
    if (!res.ok) throw new Error('HTTP ' + res.status)
    home.value = await res.json()
    error.value = ''
  } catch (e) {
    error.value = String(e)
  }
}

async function loadBoard() {
  try {
    const res = await authFetch('/api/oi-cache')
    if (!res.ok) return
    const json = await res.json()
    board.value = json.data || {}
    boardUpdated.value = json.updated_at || ''
  } catch (e) {
    /* board is secondary */
  }
}

const radar = ref(null)
async function loadRadar() {
  try {
    const res = await authFetch('/api/radar')
    if (!res.ok) return
    const d = await res.json()
    // normalise: when Binance has no data (e.g. a ban) the arrays come back
    // null → guard so the template's .length / v-for never crash the view.
    d.pump = d.pump || []
    d.dump = d.dump || []
    d.stocks = d.stocks || []
    radar.value = d
  } catch (e) {
    /* radar is secondary */
  }
}

const paper = ref(null)
const gamble = ref(null)
const emaOnly = ref(null)

// ---- VIP: 冥王星 (動態ATR 4H 均線收斂) strategy ----
const conv = ref(null)
async function loadConv() {
  try {
    const res = await authFetch('/api/conv')
    if (res.ok) conv.value = await res.json()
  } catch (e) {
    /* secondary */
  }
}
// admin: force-close one open trade in any strategy (recorded as 動能衰弱)
async function manualExitStrat(book, id, reload) {
  if (!(await askConfirm('確定手動出場此單?將以現價結算並標記「逾時平倉」。'))) return
  const res = await authFetch('/api/admin/manual-exit', {
    method: 'POST', headers: { 'Content-Type': 'application/json' }, body: JSON.stringify({ book, id }),
  })
  if (!res.ok) { showToast((await res.text()).trim() || '出場失敗', 'err'); return }
  showToast('已手動出場(動能衰弱)', 'ok')
  if (reload) reload()
}
// 消息雷達:刪除單筆事件(管理員)
async function deleteNewsEvent(id, reload) {
  if (!(await askConfirm('確定刪除這則消息紀錄?價格反應與統計會一併移除,無法復原。'))) return
  const res = await authFetch('/api/admin/newsalpha-delete', {
    method: 'POST', headers: { 'Content-Type': 'application/json' }, body: JSON.stringify({ id }),
  })
  if (!res.ok) { showToast((await res.text()).trim() || '刪除失敗', 'err'); return }
  showToast('已刪除', 'ok')
  if (reload) reload()
}
// 消息雷達:清除全部消息紀錄(管理員;模擬單不動)
async function clearNewsEvents(reload) {
  if (!(await askConfirm('確定清除「全部」消息紀錄?價格反應與統計會全部歸零,無法復原。(模擬單不受影響,要清請到模擬單分頁)'))) return
  const res = await authFetch('/api/admin/newsalpha-clear', { method: 'POST' })
  if (!res.ok) { showToast((await res.text()).trim() || '清除失敗', 'err'); return }
  const d = await res.json()
  showToast(`已清除 ${d.deleted || 0} 則`, 'ok')
  if (reload) reload()
}
// 後台的功能分頁。標籤權限與策略設定已抽成獨立元件,各自載自己的資料。
const adminTab = ref('users')
const ADMIN_TABS = [
  ['users', '使用者'],
  ['perms', '標籤權限'],
  ['strat', '策略設定'],
  ['site', '站台設定'],
  ['notice', '登入公告'],
  ['refrules', '推廣規則'],
  ['push', '即時推播'],
]

// public: 策略類型標籤 + 風控警語旗標(給各策略頁用)
const stratMeta = ref({})
async function loadStratMeta() {
  try {
    const res = await authFetch('/api/strat-meta')
    if (res.ok) stratMeta.value = await res.json()
  } catch (e) {
    /* secondary */
  }
}
function stratTagsOf(name) { const m = stratMeta.value[name]; return (m && m.tags) || [] }
// 策略標頭徽章(依分頁層級):VIP 策略 / 管理策略 / 會員策略
function stratBadge(tab) { const r = tabNeed(tab); return r === 'vip' ? 'VIP 策略' : r === 'admin' ? '管理策略' : r === 'member' ? '會員策略' : '策略' }
function stratRisky(name) { const m = stratMeta.value[name]; return !!(m && m.show_risk) }
// 分頁 → 策略 key。微策略分頁名本身就是 key(meanrev/bollema/pulsar…),
// 只有雷達三本的分頁名與 book 名不同。
const STRAT_KEY_BY_TAB = { paper: 'main', gamble: 'gamble', emaonly: 'emaonly', conv: 'conv' }
const curStrat = computed(() => STRAT_KEY_BY_TAB[mainTab.value] || mainTab.value)

// ---- admin: 海王星(布林EMA)----
const bollema = ref(null)
async function loadBollema() {
  try {
    const res = await authFetch('/api/admin/bollema')
    if (res.ok) bollema.value = await res.json()
  } catch (e) {
    /* secondary */
  }
}
const pulsarv3 = ref(null)
async function loadPulsarV3() {
  try {
    const res = await authFetch('/api/pulsarv3')
    if (res.ok) pulsarv3.value = await res.json()
  } catch (e) {
    /* secondary */
  }
}
const pulsarv12 = ref(null)
async function loadPulsarV12() {
  try {
    const res = await authFetch('/api/pulsarv12')
    if (res.ok) pulsarv12.value = await res.json()
  } catch (e) {
    /* secondary */
  }
}
const pulsarv14 = ref(null)
async function loadPulsarV14() {
  try {
    const res = await authFetch('/api/pulsarv14')
    if (res.ok) pulsarv14.value = await res.json()
  } catch (e) {
    /* secondary */
  }
}
const pulsarv13 = ref(null)
async function loadPulsarV13() {
  try {
    const res = await authFetch('/api/pulsarv13')
    if (res.ok) pulsarv13.value = await res.json()
  } catch (e) {
    /* secondary */
  }
}
const donchian = ref(null)
async function loadDonchian() {
  try {
    const res = await authFetch('/api/donchian')
    if (res.ok) donchian.value = await res.json()
  } catch (e) {
    /* secondary */
  }
}
const donchianv2 = ref(null)
async function loadDonchianV2() {
  try {
    const res = await authFetch('/api/donchianv2')
    if (res.ok) donchianv2.value = await res.json()
  } catch (e) {
    /* secondary */
  }
}
const donchianv3 = ref(null)
async function loadDonchianV3() {
  try {
    const res = await authFetch('/api/donchianv3')
    if (res.ok) donchianv3.value = await res.json()
  } catch (e) {
    /* secondary */
  }
}
const donchianv4 = ref(null)
async function loadDonchianV4() {
  try {
    const res = await authFetch('/api/donchianv4')
    if (res.ok) donchianv4.value = await res.json()
  } catch (e) {
    /* secondary */
  }
}
const donchianv5 = ref(null)
async function loadDonchianV5() {
  try {
    const res = await authFetch('/api/donchianv5')
    if (res.ok) donchianv5.value = await res.json()
  } catch (e) {
    /* secondary */
  }
}
const donchianv6 = ref(null)
async function loadDonchianV6() {
  try {
    const res = await authFetch('/api/donchianv6')
    if (res.ok) donchianv6.value = await res.json()
  } catch (e) {
    /* secondary */
  }
}
// 唐奇安:這一小時的處理紀錄(後端 dc_diag),查「v2 有進、這本沒進」用
const dcDiag = computed(() => {
  const d = microState.value && microState.value.dc_diag
  if (!d) return null
  const hm = (ms) => { const t = new Date(ms); return String(t.getHours()).padStart(2, '0') + ':' + String(t.getMinutes()).padStart(2, '0') }
  const warns = []
  if (d.retired) warns.push('⛔ 這個版本已停用:不再進場,持倉照常管理')
  if (d.disabled) warns.push('⚠️ 進場開關是關的(後台 → 策略設定)')
  if (d.boot) warns.push('開機後第一小時:只管持倉、不進場')
  if (d.drop) warns.push(`⚠️ ${d.drop} 個幣整點過 10 分鐘還抓不到 K 線,這小時放棄`)
  if (d.err) warns.push('⚠️ 處理出錯:' + d.err)
  const parts = [`${hm(d.hour)} 這一輪:處理 ${d.done}/${d.coins} 個幣`, `突破訊號 ${d.sigs}`, `進場 ${d.entered}`]
  if (d.held) parts.push(`已持有 ${d.held}`)
  if (d.cool) parts.push(`冷卻中 ${d.cool}`)
  if (d.retail) parts.push(`散戶擠同邊 ${d.retail}`)
  if (d.market) parts.push(`大盤一起漲不做多 ${d.market}`)
  parts.push(`更新 ${hm(d.at)}`)
  return { text: [parts.join(' · '), ...warns].join(' ｜ '), warn: warns.some((w) => w.startsWith('⚠️')) }
})
const donchianv8 = ref(null)
async function loadDonchianV8() {
  try {
    const res = await authFetch('/api/donchianv8')
    if (res.ok) donchianv8.value = await res.json()
  } catch (e) {
    /* secondary */
  }
}
const donchianv9 = ref(null)
async function loadDonchianV9() {
  try {
    const res = await authFetch('/api/donchianv9')
    if (res.ok) donchianv9.value = await res.json()
  } catch (e) {
    /* secondary */
  }
}
const donchianv10 = ref(null)
async function loadDonchianV10() {
  try {
    const res = await authFetch('/api/donchianv10')
    if (res.ok) donchianv10.value = await res.json()
  } catch (e) {
    /* secondary */
  }
}
const donchianv7 = ref(null)
async function loadDonchianV7() {
  try {
    const res = await authFetch('/api/donchianv7')
    if (res.ok) donchianv7.value = await res.json()
  } catch (e) {
    /* secondary */
  }
}
const volbrk = ref(null)
// 側欄數字只算真的持倉(待觸發的計畫一天可能上百筆,不算)
const volbrkHeld = computed(() => (volbrk.value?.open || []).filter((t) => t.status === 'open').length)
async function loadVolBrk() {
  try {
    const res = await authFetch('/api/volbrk')
    if (res.ok) volbrk.value = await res.json()
  } catch (e) {
    /* secondary */
  }
}
const orderblockv2 = ref(null)
async function loadOrderBlockV2() {
  try {
    const res = await authFetch('/api/orderblockv2')
    if (res.ok) orderblockv2.value = await res.json()
  } catch (e) {
    /* secondary */
  }
}
// 爆量脈搏面板(全市場相對爆量斥候,純觀察)
const surge = ref(null)
const surgeSort = ref('surge_x')
async function loadSurge() {
  try {
    const res = await authFetch('/api/admin/surge')
    if (res.ok) surge.value = await res.json()
  } catch (e) {
    /* secondary */
  }
}
const surgeRows = computed(() => {
  const rows = (surge.value || []).slice()
  const k = surgeSort.value
  rows.sort((a, b) => (b[k] ?? 0) - (a[k] ?? 0))
  return rows
})
const srmtf = ref(null)
async function loadSRMTF() {
  try {
    const res = await authFetch('/api/srmtf')
    if (res.ok) srmtf.value = await res.json()
  } catch (e) {
    /* secondary */
  }
}
// admin: wipe a strategy book's simulated trades (memory + DB), then reload it.
async function clearStrat(book, loader, closedOnly) {
  const msg = closedOnly
    ? '確定清除此策略「已結束」的單?進行中的開倉單會保留(並沿用新規則)。'
    : '確定清空此策略的全部模擬單(含進行中)?此動作無法復原。'
  if (!(await askConfirm(msg))) return
  const url = '/api/admin/strat-clear?book=' + book + (closedOnly ? '&scope=closed' : '')
  const res = await authFetch(url, { method: 'POST' })
  if (res.ok && loader) loader()
}
// current book name for the shared strategy section (星軌/超新星/銀河)
const curPaperBook = computed(() => ({ paper: 'main', gamble: 'gamble', emaonly: 'emaonly' }[mainTab.value]))
// the three mean-reversion tabs share one layout; meta drives the unified section.
const microMeta = {
  bollema: {
    title: '海王星', load: loadBollema, get: () => bollema.value,
    help: "‼️此訊號為保守策略‼️<br>波動較低，<br>但有機會在行情出來後延續下去。<br><b>分批止盈</b>:TP1/TP2 位在進場→最終止盈的 40%/70%,分三批出場,TP1 後止損移保本、TP2 後移 TP1。<br>下單前務必確認倉位使用總本金「2%」<br>槓桿不超過「25-40x」<br>🌟若遇到盤整行情，可往其他策略觀察更好的交易機會。<br><br>「此為幣種策略分享，不構成任何投資建議。」",
  },
  pulsarv3: {
    title: '脈衝星v3 · 收盤確認才進 · 15m', load: loadPulsarV3, get: () => pulsarv3.value,
    help: '<b>⛔ 2026-12-04 起從 VIP 撤回管理員區</b>（原 VIP「脈衝星」；VIP 的「脈衝星」改由原本的 v12 上架）。規則不變：15 分鐘 K 收盤確認脈衝星條件才進場，分批止盈 1R / 2R + 追尾。<br><br>原 VIP 說明：‼️此策略只做多單，小止損換大盈利‼️<br>此為幣種分享，不代表任何投資建議，建議搭配技術分析進場。<br><br>建議使用總本金：1%<br>建議槓桿：25x-30x',
  },


  pulsarv12: {
    title: '脈衝星', load: loadPulsarV12, get: () => pulsarv12.value,
    help: '‼️此策略只做多單，小止損換大盈利‼️<br>此為幣種分享，不代表任何投資建議，建議搭配技術分析進場。<br><br>建議使用總本金：1%<br>建議槓桿：25x-30x',
    // 2026-12-04:原「脈衝星v12」升上 VIP、更名「脈衝星」(規則不變:15m 條件盤中一成立就進,分批止盈 1R / 2R + 追尾)
  },
  pulsarv13: {
    title: '脈衝星v13 · 跌深後的強勢爆量反彈 · 0.75R 全出 · 15m', load: loadPulsarV13, get: () => pulsarv13.value,
    help: '<b>一句話：脈衝星的爆量訊號，只做「跌了一段之後、帶量的強勢反彈」，到 0.75R 一次全出。</b><br><b>【為什麼】</b>回測脈衝星 v3 / v12 共 6,000 多筆實際訊號（15 分鐘 K 線重播、照分批實際計算）：在 24 小時高點附近的爆量追多最容易回落，整體是虧的；跌下來後才出現、量夠大、已經站上均線的反彈，才有後續。<br><b>【進場：脈衝星（v3）的收盤訊號 + 四個條件都要成立】</b><br>　① 收盤價離前 24 小時（96 根 15m）最高價 <b>≥ 4%</b>（不追在高點附近的爆量）；<br>　② 最近 6 根（含這根）最大量 <b>≥ 3.5 倍</b>基準量（量不夠的反彈最常彈一下就回落；v3 原本是 2.5 倍）；<br>　③ 收盤高於 15m EMA20 <b>≥ 0.5 個 ATR</b>（反彈已經有力道）；<br>　④ BTC 前 4 小時<b>沒有上漲</b>（大盤偏弱時的反彈表現反而比較好；抓不到 BTC 資料就不進）。<br><b>【出場】</b>止損同脈衝星（收盤 − 前 10 根最低價，0.8～4 ATR）= 1R；<b>止盈 = 進場 + 0.75R，一次全部出場</b>（不分批、不移保本、不追尾——回測裡追尾很少跑得出來，反而常把已經到手的吐回去）；4 小時沒碰到就以收盤出場；同一幣出場後冷卻 4 小時。<br><b>【欄位 / CSV】</b>每筆會記：離 24h 高點 %（high24_dist）、近 6 根最大量倍數（spike_x）、離 EMA20 幾個 ATR（ema_dist）、BTC 前 4h %（btc_4h），以及進場後 1 / 2 / 4 / 8 小時的價格變化，之後拿實盤資料回頭驗證每個條件。<br><b>【回測（扣 0.1% 手續費）】</b>v3 訊號（8/28～11/18）127 筆、每筆平均 +0.72%；v12 訊號（10/04～11/20）143 筆、每筆 +0.68%；勝率約 60%，兩本資料每個月都是正的。三個門檻各換 3 種數值（27 組）也全部為正。單量約一天 1～2 筆。<br><b>【要注意】</b>每筆優勢不大（停損 / 止盈都約 ±3%，靠勝率），實際停損滑價會吃掉一部分；樣本約 130 筆、門檻是從同一批資料找的，要看實盤。<br><b>【幣池】</b>同脈衝星：爆量脈搏熱名單。<br><br>⚠️ 觀察用，只記錄、不會自動下真單。非投資建議。',
  },
  pulsarv14: {
    title: '脈衝星v14 · BTC 偏弱 + RSI 沒過熱 · 1.5R 全出 · 15m', load: loadPulsarV14, get: () => pulsarv14.value,
    help: '<b>一句話：脈衝星的爆量訊號，只在「大盤偏弱、這個幣還沒漲過頭」的時候做，給比較大的空間：到 1.5R 一次全出，最多抱 8 小時。</b><br><b>【進場：脈衝星（v3）的收盤訊號 + 兩個條件】</b><br>　① <b>BTC 前 24 小時跌 ≥ 0.8%</b>（96 根 15m 收盤對收盤；抓不到 BTC 資料就不進）；<br>　② 這個幣 <b>RSI(14) ≤ 66</b>（還沒過熱；用最近 14 根漲跌的簡單平均算）。<br><b>【出場】</b>止損同脈衝星（收盤 − 前 10 根最低價，0.8～4 ATR）= 1R；<b>止盈 = 進場 + 1.5R，一次全部出場</b>（不分批、不移保本）；<b>8 小時</b>沒碰到就以收盤出場；同一幣出場後冷卻 4 小時。<br><b>【怎麼找出來的】</b>用脈衝星 v3 8～10 月的訊號找規則，再拿完全沒看過的資料檢驗：v3 11～12 月 163 筆每筆 +0.33%、v12 11～12 月 356 筆每筆 +0.28%、v13 同期實盤 34 筆每筆 +0.67%（扣 0.1% 手續費）；換成風險單位每筆約 +0.03～0.13R，五份資料都是正的。門檻換掉（BTC −0.5～−1.6%、RSI 60～72）大多仍為正。同一套檢驗下，v13 的規則在新資料上只有 −0.12%～+0.31%。<br><b>【欄位 / CSV】</b>每筆記：BTC 前 24h %（btc_24h）、RSI(14)（rsi14），以及原本的進場因子與進場後 1 / 2 / 4 / 8 小時價格變化。<br><b>【要注意】</b>優勢很薄（每筆約 +0.3%，以 R 計不到 0.1R），實際滑價會吃掉一部分；單量約一天 3～4 筆。跟 v13 並排看實盤。<br><b>【幣池】</b>同脈衝星：爆量脈搏熱名單。<br><br>⚠️ 觀察用，只記錄、不會自動下真單。非投資建議。',
  },


  donchian: {
    title: '唐奇安 · 長通道突破 168 / 12 · 1h', load: loadDonchian, get: () => donchian.value,
    help: '<b>一句話：價格收盤突破過去 7 天的最高價就追多（跌破 7 天最低就追空），讓趨勢一路跑，跌破 12 小時低點才出場。</b><br><b>【進場】</b>每根 1 小時 K 收盤時檢查：收盤價高於前 168 根（7 天）的最高價 → 下一根開盤做多；低於前 168 根的最低價 → 下一根開盤做空。只看收盤，盤中衝破又收回去不算。同一個幣同時只有一個方向，不加碼。<br><b>【出場：先碰到哪個用哪個】</b>① <b>通道出場</b>（等於移動停利）：多單收盤跌破前 12 根的最低價、空單收盤突破前 12 根的最高價 → 下一根開盤平倉。這條線會跟著價格走，賺錢時會自動鎖住大部分獲利。② <b>初始停損</b>（固定不動）：進場價 ∓ 3 × ATR(24)。ATR 是進場訊號那根往前 24 根的平均真實波幅。盤中碰到就出場；跳空直接越過停損價就用開盤價成交。<br><b>沒有固定止盈</b>，獲利全靠通道出場，讓趨勢單一路抱著。平倉的那一根如果剛好反向突破，可以馬上<b>反手</b>。<br><b>【ATR(24) 欄】</b>因為沒有止盈，原本的 TP 欄改成顯示<b>目前的 ATR(24)</b>（最新 24 根已收 1 小時 K 的平均真實波幅），下面的小字是它佔現價的 %，每個整點收盤後更新。滑鼠移上去可以看進場時的 ATR（停損用的那個），和現價離停損還有幾個 ATR。<br><b>【給之後調整止盈止損用的欄位】</b>R = 進場到停損的距離（3 × 進場時 ATR），用 R 看不同波動的幣才能放在一起比。<b>最大獲利 / 最大回撤</b>：進場後最有利 / 最不利到哪，下面小字是幾 R（例如最後賺錢的單大多沒跌超過 −0.5R，就代表停損可以縮）；<b>高點時間</b>：最大獲利出現在進場後第幾小時（看要不要加時間出場、或過多久收緊出場線）；<b>回吐</b>：最大獲利 − 目前 / 最後損益，從最高點吐回多少 R（常常漲到 +2R 卻只剩 +0.5R 出場，就值得考慮分批止盈）；<b>通道出場</b>（進行中）：目前的移動出場線在哪、離現價幾個 ATR，滑鼠移上去看在這個價出場大約賺賠多少（實盤可以直接拿來掛單）。<br><b>【幣池】</b>成交額前 200 的加密幣（排除代幣化股票），時間以 UTC 為準。<br><b>【實盤注意】</b>訊號要等 1 小時 K 收盤才確認，每個整點後要立刻處理；進場後停損單要馬上掛上去。系統每個整點收盤後約 1 分鐘內處理完，停損另外每 20 秒用即時價檢查。伺服器停機期間該出場的，開機後會照 K 線補出場。<br><b>【看結果的方式】</b>趨勢策略勝率通常不高，靠少數大波段賺回來；要看的是平均每筆損益和「最大獲利」欄，不要只看勝率。<br><br>⚠️ 觀察用，只記錄、不會自動下真單（實盤設定成「全部跟單」也不會帶到）。非投資建議。',
  },
  donchianv2: {
    title: '唐奇安v2 · 長通道突破 + 吊燈停利 3×ATR · 1h', load: loadDonchianV2, get: () => donchianv2.value,
    help: '<b>一句話：跟唐奇安一樣進場，多一條「吊燈停利」：從進場後最高的收盤價回落 3 個 ATR 就出場（空單反過來），讓大浮盈不會再吐成虧損，大波段照樣抱得住。</b><br><b>【進場】</b>跟唐奇安完全一樣：1 小時 K 收盤高於前 168 根（7 天）最高價 → 下一根開盤做多；低於前 168 根最低價 → 做空。同一個幣同時只有一個方向，不加碼。<br><b>【出場：三條，先碰到哪條用哪條】</b>① <b>初始停損</b>（固定不動）：進場價 ∓ 3 × ATR(24)，盤中碰到就出場，跳空越過用開盤價。② <b>通道出場</b>：多單收盤跌破前 12 根最低價（空單收盤突破前 12 根最高價）→ 下一根開盤平倉。③ <b>吊燈停利（v2 新增）</b>：每根 1 小時 K 收盤時，多單收盤價低於「進場後最高收盤價 − 3 × ATR(24)」→ 下一根開盤出場；空單收盤價高於「進場後最低收盤價 + 3 × ATR(24)」→ 下一根開盤出場。只看收盤價、不看盤中高低點；ATR 每根重算，用最新的值。同一根同時觸發 ② 和 ③ 記成通道出場。<br><b>【止損% / 止盈% 欄】</b>止損% = 初始停損離進場價幾 %。止盈% = 通道出場和吊燈停利裡比較緊的那條線，在那裡出場相對進場價是幾 %：正的（綠底）= 已經鎖住的獲利，負的 = 還沒鎖到獲利。滑鼠移上去可以看兩條線各在哪。每個整點收盤後更新。<br><b>【其他欄位】</b>ATR(24)、最大獲利 / 回撤、高點時間、回吐跟唐奇安一樣，R = 進場到初始停損的距離。<br><b>【跟唐奇安比】</b>兩本同時跑、進場完全一樣，差別只在出場；同一個幣兩邊的結果可以直接對照，看吊燈停利是不是真的少吐回獲利、又沒有太早把大波段砍掉。v2 從上線後才開始記，不會補上線前的單。<br><b>【幣池】</b>成交額前 200 的加密幣（排除代幣化股票），時間以 UTC 為準。<br><br>⚠️ 觀察用，只記錄、不會自動下真單（實盤設定成「全部跟單」也不會帶到）。非投資建議。',
  },
  donchianv3: {
    title: '唐奇安v3（已停用）· 成交額前 30 · 336 突破 + 窄通道 · 24 通道 + 吊燈 4×ATR · 1h', load: loadDonchianV3, get: () => donchianv3.value,
    help: '<b>⛔ 2026-12-27 起停止進場</b>（收斂版本：之後只留 v1 / v2 當對照、v8 當基礎、v10 試新規則）。手上的單照原本規則管理到出場，紀錄保留。<br><br><b>一句話：只做成交額前 30 的幣，等通道比平常窄（盤整夠久）之後的 14 天突破才進場；出場用 24 根通道和 4 倍 ATR 的吊燈停利，比 v2 抱得更久。</b><br><b>【幣池】</b>24 小時成交額前 30 的加密幣（排除穩定幣、代幣化股票），每小時依當下排名。<br><b>【進場：三個條件都要】</b>① 1 小時 K 收盤突破前 336 根（14 天）的最高價做多，跌破最低價做空。② 突破前的通道寬度（336 根最高 − 最低，除以收盤價）要<b>低於過去 2000 根（約 83 天）通道寬度的中位數</b>，也就是盤整得比平常窄。③ 同一個幣、同一個方向，過去 48 小時內沒有被初始停損打掉過（被吊燈停利或通道出場不算）。三個都成立 → 下一根開盤進場。<br><b>【出場：三條，先碰到哪條用哪條】</b>① <b>初始停損</b>：進場價 ∓ 3 × ATR(24)，固定不動，盤中碰到就出場。② <b>通道出場</b>：多單收盤跌破前 24 根最低價（空單突破前 24 根最高價）→ 下一根開盤平倉。③ <b>吊燈停利</b>：多單收盤價低於「進場後最高收盤價 − 4 × ATR(24)」→ 下一根開盤出場；空單反過來。只看收盤，ATR 每根重算。<br><b>【止損% / 止盈% 欄】</b>跟 v2 一樣：止損% = 初始停損離進場價幾 %；止盈% = 通道出場和吊燈停利裡比較緊的那條，在那裡出場相對進場價幾 %，正的（綠底）= 已經鎖住的獲利。滑鼠移上去看兩條線。<br><b>【跟 v2 的差別】</b>幣池只看前 30、突破通道 336 根（v2 是 168）、多了「窄通道」和「48 小時停損冷卻」兩個濾網；出場通道 24 根（v2 是 12）、吊燈 4 倍 ATR（v2 是 3 倍）。進場條件比較嚴，單會比 v2 少很多。<br><b>【資料】</b>要用到約 2340 根 1 小時 K，每個幣開機時抓一次長歷史（每分鐘最多 8 個幣，前 30 大約 4 分鐘抓完），之後每小時接上新的一根。從上線後才開始記，不補上線前的單。<br><br>⚠️ 觀察用，只記錄、不會自動下真單（實盤設定成「全部跟單」也不會帶到）。非投資建議。',
  },
  donchianv4: {
    title: '唐奇安v4（已停用）· v2 + 安靜突破才進 + 漸進鎖利 · 1h', load: loadDonchianV4, get: () => donchianv4.value,
    help: '<b>⛔ 2026-12-04 起停止進場</b>（濾網擋掉太多會跑的單：11/19～12/04 共 156 筆、每筆平均 −1.56%（五本最差），一筆 ≥ +20% 的大單都沒有）。手上的單照原本規則管理到出場，紀錄保留。<br><br><b>一句話：跟唐奇安v2一樣的突破，但只做「安靜的突破」（突破那根 K 不大、之前沒先噴一段），賺到一定程度後用階梯式鎖利，賺多的單不會整段吐回去。</b><br><b>【進場：v2 的條件 + 兩個濾網】</b>① 1 小時 K 收盤突破前 168 根（7 天）最高價做多、跌破最低價做空，下一根開盤進場。② <b>突破那根 K 的全距（最高 − 最低）≤ 突破前 ATR(24) 的 2.2 倍</b>：一根暴拉 / 暴跌的大 K 帶出來的突破不追（回測裡這種最常是拉高出貨）。③ <b>突破前 24 小時順向漲跌 ≤ 11%</b>（做多看漲幅、做空看跌幅）：已經噴過一段的不追。<br><b>【出場：v2 的三條 + 漸進鎖利，先碰到哪條用哪條】</b>初始停損 3 × ATR(24)（盤中觸價）、12 根通道出場、吊燈停利 3 × ATR（收盤破 → 下一根開盤），再加<b>漸進鎖利</b>（盤中觸價就出，停損只往有利方向移）：最大獲利到過 2R → 鎖住最大獲利的 30%；到過 +15% → 40%；+30% → 60%；+50% → 75%；+80% → 80%。最大獲利用盤中最有利的價格算。<br><b>【鎖利後冷卻】</b>同一個幣、同一個方向鎖利出場後 48 小時內不再進場（實盤發現鎖利先出場後，同一波行情再突破一次就又追進去，幾乎都買在高點）。<br><b>【止損% / 止盈% 欄】</b>止損% = 初始停損離進場價幾 %。止盈% = 通道出場、吊燈停利、鎖利停損三條裡最緊的那條，在那裡出場相對進場價幾 %，正的（綠底）= 已鎖住的獲利。滑鼠移上去看三條線。<br><b>【回測（11/04～11/14，403 筆實際單重播）】</b>單量約 v2 的 4 成（每天約 15 筆）、勝率 67%（震盪時約 47%、順勢時約 78%，長期預期 55～65%）、平均每筆 +0.8R（v2 +0.22R）、累積最大回落 −5R（v2 −69R）；到過 +15% 的單沒有收負的、平均留住最高點的 68%。代價：+50% 以上的超大單會少很多（很多是從暴拉 K 起漲的，會被濾網擋掉）。<br><b>【幣池】</b>成交額前 200 的加密幣（排除代幣化股票），時間以 UTC 為準。從上線後才開始記，不補上線前的單。<br><br>⚠️ 觀察用，只記錄、不會自動下真單（實盤設定成「全部跟單」也不會帶到）。非投資建議。',
  },
  donchianv5: {
    title: '唐奇安v5（已停用）· v2 + 緩漲或強勢才進 + 漸進鎖利 · 1h', load: loadDonchianV5, get: () => donchianv5.value,
    help: '<b>⛔ 2026-12-04 起停止進場</b>（11/19～12/04 合計 −310%，比 v6（−178%）差，進場條件沒有幫上忙）。手上的單照原本規則管理到出場，紀錄保留。<br><br><b>一句話：唐奇安v2 的突破，只擋掉「之前沒怎麼動、突然一根暴拉」的那種（最常是拉高出貨），緩漲型和已經在走的強勢幣都照做，目的是把 v2 的大單留下來；出場跟 v4 一樣用漸進鎖利。</b><br><b>【進場：v2 的條件 + 二選一】</b>① 1 小時 K 收盤突破前 168 根（7 天）最高價做多、跌破最低價做空，下一根開盤進場。再要求下面兩個條件<b>至少符合一個</b>：<br>　(a) <b>突破那根 K 的全距 ≤ 突破前 ATR(24) 的 2.5 倍</b>（緩漲型的突破）；<br>　(b) <b>突破前 72 小時已經順向走了 15% 以上</b>（做多看漲幅、做空看跌幅；已經在走的強勢幣再突破，回測裡大單幾乎都來自這群）。<br>兩個都不符合才不進。<br><b>【出場：跟 v4 一樣，先碰到哪條用哪條】</b>初始停損 3 × ATR(24)、12 根通道出場、吊燈停利 3 × ATR，再加<b>漸進鎖利</b>（盤中觸價就出，停損只往有利方向移）：最大獲利到過 2R → 鎖 30%；+15% → 40%；+30% → 60%；+50% → 75%；+80% → 80%。<br><b>【鎖利後冷卻】</b>同一個幣、同一個方向鎖利出場後 48 小時內不再進場（實盤發現鎖利先出場後，同一波行情再突破一次就又追進去，幾乎都買在高點）。<br><b>【止損% / 止盈% 欄】</b>止損% = 初始停損離進場價幾 %。止盈% = 通道、吊燈、鎖利停損三條裡最緊的那條，正的（綠底）= 已鎖住的獲利。<br><b>【回測（11/04～11/14，403 筆實際單重播）】</b>單量約 v2 的 7 成、勝率 58%、總獲利 +160R（v2 +90R）、累積最大回落 −6R（v2 −57R），前後兩段都比 v2 好；v2 那 12 筆最高到過 +50% 的大單全部會進，合計留下 +380%（v2 +368%）。跟 v4 比：v4 勝率較高（67%）但大單只剩 2 筆。<br><b>【要注意】</b>大單多是 1 小時內衝上去的插針，留住的大約是最高點的 3～5 成，不會是 8、9 成；「前 72 小時 ≥ 15%」這群樣本還不多，多頭行情時符合的幣會變多。<br><b>【幣池】</b>成交額前 200 的加密幣（排除代幣化股票），時間以 UTC 為準。從上線後才開始記，不補上線前的單。<br><br>⚠️ 觀察用，只記錄、不會自動下真單（實盤設定成「全部跟單」也不會帶到）。非投資建議。',
  },
  donchianv6: {
    title: '唐奇安v6（已停用）· v2 + 停損最多 10% + 賺過的單最少留 +5% · 1h', load: loadDonchianV6, get: () => donchianv6.value,
    help: '<b>⛔ 2026-12-27 起停止進場</b>（由 v8 取代：v8 = v6 + 提早保護）。手上的單照原本規則管理到出場，紀錄保留。<br><br><b>一句話：進場完全跟唐奇安v2 一樣（不加濾網），停損最多 −10%，賺到 +10% 以上就開始鎖利，讓賺過的單出場時盡量都還有 +5% 以上。</b><br><b>【進場】</b>跟 v2 一樣：1 小時 K 收盤突破前 168 根（7 天）最高價做多、跌破最低價做空，下一根開盤進場。<br><b>【停損】</b>3 × ATR(24)，但如果離進場價超過 10%，就改成進場價 ∓ 10%（停損很寬的單照樣進，只是最多虧 10%）。<br><b>【鎖利（盤中碰到就出，停損只往上移）】</b>最大獲利到過 <b>+10%</b> → 停損移到 <b>+5.5%</b>；之後每多漲 1%，停損再往上 0.5%（到過 +15% 時在 +8%）；到過 <b>+20%</b> → 鎖住最大獲利的 <b>55%</b>；到過 <b>+30% 以上</b> → 鎖住 <b>75%</b>。v2 原本的 12 根通道出場、吊燈 3 × ATR 照樣保留，先碰到哪條用哪條。<br><b>【鎖利後冷卻】</b>同一個幣、同一個方向鎖利出場後 48 小時內不再進場（避免同一波行情在高點追第二次）。<br><b>【止損% / 止盈% 欄】</b>止損% = 初始停損離進場價幾 %（最多 −10%）。止盈% = 通道、吊燈、鎖利停損三條裡最緊的那條，正的（綠底）= 已鎖住的獲利。<br><b>【回測（11/04～11/18，453 筆實際單重播，每筆同樣倉位）】</b>總獲利 +472%（v2 +336%）、最大回落 −163%（v2 −448%）、勝率 43%；最大獲利到過 +10% 的單，94% 出場時還有 +5% 以上（v2 60%）。這組參數是在「到過 +10% 的單至少 85% 保住 +5%」的條件下搜尋出來的，前後兩段都比較好；實際表現可能比回測差。<br><b>【幣池】</b>成交額前 200 的加密幣（排除代幣化股票），時間以 UTC 為準。從上線後才開始記，不補上線前的單。<br><br>⚠️ 觀察用，只記錄、不會自動下真單（實盤設定成「全部跟單」也不會帶到）。非投資建議。',
  },
  donchianv7: {
    title: '唐奇安v7（已停用）· v6 + 散戶已經擠同一邊就不進 · 1h', load: loadDonchianV7, get: () => donchianv7.value,
    help: '<b>⛔ 2026-12-27 起停止進場</b>（收斂版本：之後只留 v1 / v2 當對照、v8 當基礎、v10 試新規則）。手上的單照原本規則管理到出場，紀錄保留。<br><br><b>一句話：唐奇安v6 的全部規則，再多一個條件——突破前一天散戶已經跟著擠到同一邊，就不進。</b><br><b>【為什麼】</b>很多單是「進場那根就是最高點」：突破前散戶已經一路追進同方向，突破時該進的人都進了，後面沒人接，就從進場開始回落。反過來，突破時散戶還在做反方向，他們會被迫停損（軋空 / 軋多），幫價格繼續推——回測裡最大的那幾筆單一半出自這種情況。<br><b>【進場】</b>跟 v2 / v6 一樣：1 小時 K 收盤突破前 168 根（7 天）最高價做多、跌破最低價做空，下一根開盤進場。<b>再看散戶多空帳戶比</b>（Binance 公開資料，每 5 分鐘）：進場前 24 小時，這個比例<b>往我們的方向變動超過 5%</b>（例如做多時多空比 1.50 → 1.58，做空時反過來）就不進。抓不到資料（新幣或 API 失敗）照常進場。<br><b>【停損 / 鎖利 / 冷卻】</b>完全同 v6：停損 3 × ATR(24) 但最多 −10%；最大獲利到過 +10% → 停損 +5.5%，每多 1% 再 +0.5%（+15% 時 +8%），+20% 鎖 55%，+30% 以上鎖 75%；v2 的 12 根通道、吊燈 3 × ATR 保留；鎖利出場後同幣同方向 48 小時不再進。<br><b>【CSV 的 long_acct 欄】</b>進場當下散戶做多帳戶的比例（0～1）。<br><b>【回測（11/04～11/18，453 筆實際單重播，出場都用 v6，每筆同樣倉位）】</b>擋掉約 3 成的單，總獲利 +614%（v6 +472%）、最大回落 −123%（v6 −174%）、勝率 46%（v6 43%）；≥ +20% 的 14 筆大單全部保留，被擋掉的單最好只有 +15.6%。做多、做空分開看都有改善，門檻用 3%～8% 都比 v6 好。<b>但不是每一段都比較好</b>（四段裡有一段變差），而且只有 14 天資料、門檻也是從這段資料挑的，實際表現可能比回測差——主要看跟 v6 並排的實盤結果。<br><b>【幣池】</b>成交額前 200 的加密幣（排除代幣化股票），時間以 UTC 為準。從上線後才開始記，不補上線前的單。<br><br>⚠️ 觀察用，只記錄、不會自動下真單（實盤設定成「全部跟單」也不會帶到）。非投資建議。',
  },  donchianv8: {
    title: '唐奇安v8 · v6 + 賺過 3% 就保本、5% 鎖 2%、8% 鎖 4% · 1h', load: loadDonchianV8, get: () => donchianv8.value,
    help: '<b>一句話：唐奇安v6 的進場，加上「賺過就先保護」：最大獲利到過 +3% 就保本，+5% 鎖 +2%，+8% 鎖 +4%，之後接 v6 原本的鎖利。</b><br><b>【為什麼】</b>11/19 之後 v6 的單有 7 成賺過 +3%、一半以上賺過 +5%，可是其中很多最後打到停損（賺過 +3% 又虧錢的 146 筆、合計 −665%）——進場沒那麼差，是 +3%～+10% 這一段沒有保護。<br><b>【進場】</b>跟 v2 / v6 一樣：1 小時 K 收盤突破前 168 根（7 天）最高價做多、跌破最低價做空，下一根開盤進場。<br><b>【出場】</b>停損 3 × ATR(24)，最多 −10%。<b>最大獲利到過 +3% → 停損移到 +0.2%（保本）；+5% → +2%；+8% → +4%</b>；之後接 v6：+10% → +5.5%，每多 1% 再 +0.5%（+15% 時 +8%），+20% 鎖 55%、+30% 以上鎖 75%。<b>保護線只在每小時收盤後更新</b>（用已收 K 的最大獲利），盤中只檢查有沒有碰到——盤中插針碰到 +3% 又馬上回落，不會被保本洗掉。v2 的 12 根通道、吊燈 3 × ATR 保留，先碰到哪條用哪條；鎖利出場後同幣同方向 48 小時不再進。<br><b>【止損% / 止盈% 欄】</b>止損% = 初始停損離進場價幾 %。止盈% = 通道、吊燈、保護線三條裡最緊的那條，正的（綠底）= 已鎖住的獲利。<br><b>【回測（v2 實際進場 11/09～12/03，670 筆，每筆同倉位，扣 0.1%）】</b>合計 +567%、最大回落 −155%、勝率 66%（v6 +228% / −347% / 42%）；11/09～19、11/19～27、11/27～12/03 三段都比 v6 好；三道門檻各前後調整（10 組）結果都差不多。代價是 ≥ +20% 的大單少一些（16 → 13）。<br><b>【2026-12-27 修正】</b>收盤後才算出新的保護線、但價格早就跌回線下時，以前仍用保護價記出場，獲利記得太高（12/04～12/27 網站 +664%，重算約 +356%）。現在改用下一根開盤價出場。修正前的紀錄沒有改。<br><b>【幣池】</b>成交額前 200 的加密幣（排除代幣化股票），時間以 UTC 為準。從上線後才開始記。<br><br>⚠️ 觀察用，只記錄、不會自動下真單。非投資建議。',
  },
  donchianv9: {
    title: '唐奇安v9（已停用）· v8 + 盤整夠窄（7 天 ≤ 25%）才進 · 1h', load: loadDonchianV9, get: () => donchianv9.value,
    help: '<b>⛔ 2026-12-27 起停止進場</b>（「盤整夠窄才進」在上線後的資料沒有用：12/06 之後最窄的那組反而虧最多）。手上的單照原本規則管理到出場，紀錄保留。<br><br><b>一句話：唐奇安v8，再加一個進場條件——突破之前的 7 天要盤整得夠窄（最高 / 最低價差 ≤ 25%）才做。</b><br><b>【為什麼】</b>回測把 670 筆單依「突破前 7 天通道有多寬」分五組：盤整越窄，突破後越能走（最窄那組每筆 +1.8%，最寬那組 +0.35%）；在 11/09～19、11/19～27、11/27～12/03 三段，≤ 25% 的那批都是賺的。寬通道的突破常常只是大波動裡的一次假突破。<br><b>【進場】</b>v2 的 168 根突破，再要求突破前 168 根（不含突破那根）的最高價 ÷ 最低價 − 1 ≤ 25%。<br><b>【出場】</b>停損 3 × ATR(24)，最多 −10%。<b>最大獲利到過 +3% → 停損移到 +0.2%（保本）；+5% → +2%；+8% → +4%</b>；之後接 v6：+10% → +5.5%，每多 1% 再 +0.5%（+15% 時 +8%），+20% 鎖 55%、+30% 以上鎖 75%。<b>保護線只在每小時收盤後更新</b>（用已收 K 的最大獲利），盤中只檢查有沒有碰到——盤中插針碰到 +3% 又馬上回落，不會被保本洗掉。v2 的 12 根通道、吊燈 3 × ATR 保留，先碰到哪條用哪條；鎖利出場後同幣同方向 48 小時不再進。<br><b>【止損% / 止盈% 欄】</b>止損% = 初始停損離進場價幾 %。止盈% = 通道、吊燈、保護線三條裡最緊的那條，正的（綠底）= 已鎖住的獲利。<br><b>【回測（同 v8）】</b>327 筆、每筆平均 +1.18%（v8 +0.85%）、合計 +386%、最大回落 −81%（v8 −155%），三段都是正的（+333 / +24 / +28）；門檻用 20% 也三段都正。<b>代價</b>：單量少一半，≥ +20% 的大單從 13 筆變 4 筆——總獲利比 v8 少，但每筆比較有把握、回落小很多。<br><b>【要注意】</b>只有 3 週多的資料、門檻是從同一批資料找的；跟 v8 並排看實盤。<br><b>【幣池】</b>同 v8。<br><br>⚠️ 觀察用，只記錄、不會自動下真單。非投資建議。',
  },
  donchianv10: {
    title: '唐奇安v10 · v8 + 大盤一起漲時不做多 · 1h', load: loadDonchianV10, get: () => donchianv10.value,
    help: '<b>一句話：唐奇安v8，再加一個條件——市場上超過 60% 的幣在 24 小時內上漲時，不做多。做空不受影響。</b><br><b>【為什麼】</b>大家一起漲的時候，做多突破多半是被大盤帶上去的，不是這個幣自己有買盤，突破後很容易跌回來。<br><b>【進場】</b>跟 v2 / v8 一樣：1 小時 K 收盤突破前 168 根（7 天）最高價做多、跌破最低價做空，下一根開盤進場。<b>做多時再看大盤</b>：成交額前 200 的加密幣裡，最新收盤價高於 24 小時前的比例超過 60% → 不進。這一小時抓到 K 線的幣不到 100 個（算不準）也不做多。上面那行處理紀錄的「大盤一起漲不做多」就是被這條擋掉的數量。<br><b>【出場】</b>完全同 v8：停損 3 × ATR(24)，最多 −10%；最大獲利到過 +3% → 保本（+0.2%），+5% → +2%，+8% → +4%，+10% → +5.5%，每多 1% 再 +0.5%，+20% 鎖 55%、+30% 以上鎖 75%；保護線每小時收盤後更新，盤中碰到就出；12 根通道、吊燈 3 × ATR 保留；鎖利出場後同幣同方向 48 小時不再進。<br><b>【回測（11/09～12/27 實際進場，用 v8 出場重播，扣 0.1%）】</b>被擋掉的多單：11/09～12/04 共 95 筆 −121%、12/06～12/27 共 177 筆 −139%；留下的多單 +112% / +44%。門檻 50%～70% 方向都一樣。<br><b>【要注意】</b>這條規則是看過這段資料才找到的，要看上線後的單才知道有沒有用——跟 v8 並排比。<br><b>【幣池】</b>同 v8。從上線後才開始記。<br><br>⚠️ 觀察用，只記錄、不會自動下真單（實盤設定成「全部跟單」也不會帶到）。非投資建議。',
  },

  volbrk: {
    title: '波動突破 · 開盤 + 0.5×前日振幅 · 只做多 · 日內', load: loadVolBrk, get: () => volbrk.value,
    help: '<b>一句話：每天先算好「今天開盤 + 半個昨天振幅」這條線，價格衝過去就買，當天收盤（台北早上 8:00）一定賣掉。只做多。</b><br><b>【每天兩條線】</b>以 UTC 日為準（台北早上 8:00 換日）。前一日振幅 = 昨天最高 − 最低。<b>上緣</b> = 今天開盤 + 0.5 × 前一日振幅；<b>下緣</b> = 今天開盤 − 0.5 × 前一日振幅。<br><b>【趨勢過濾】</b>昨天收盤要在 20 日均線之上，今天才可以做多；否則今天不做。<br><b>【進場】</b>價格碰到上緣就以上緣買進（等於掛在上緣的突破買單；那一小時開盤就跳空在上緣之上，就用開盤價成交）。<b>每天最多一筆。</b>以下兩種情況當天不再交易：同一根 1 小時 K 同時碰到上緣和下緣（方向不明）、或先碰到下緣。<br><b>【出場】</b>UTC 換日那一刻（台北早上 8:00）用當天收盤價平倉，不留倉過夜。<b>沒有停損、也沒有止盈</b>，單筆最大虧損就是當天剩下時間的跌幅。<br><b>【最大回撤欄】</b>進場後到平倉前，價格最低跌到比進場價低多少 %（紅字）。進場那一小時用 1 分鐘 K 只算碰到上緣之後的部分，之後用每小時低點，盤中再用即時價補。累積一陣子後可以拿來判斷：如果設停損，會砍掉哪些後來其實賺錢的單、又能少虧多少。<br><b>【1H / 2H / 4H / 8H / 16H 欄】</b>進場後過了這麼多小時，價格比進場價漲跌多少 %（看的是「一直抱著」會怎樣，跟換日平倉無關，所以 16H 常常會超過平倉時間）。時間到了約 1 分鐘內自動補上，「待」= 時間還沒到。可以用來看換日平倉是不是太早或太晚。<br><b>【高點時間 / 回吐欄】</b>高點時間 = 最大獲利出現在進場後第幾小時；回吐 = 最大獲利 − 目前（或最後）損益，從最高點吐回去多少 %。如果常常中午前就到高點、到換日時吐回一大段，就代表可以考慮提早出場或加止盈。<br><b>【頁面上的「待觸發」】</b>今天趨勢過關、還沒碰到任何一條線的幣，「進場/觸發」欄就是今天的上緣（可以直接拿去掛條件單）；碰到下緣或同一根碰兩條線的就會從列表消失。「換日平倉」欄是離收盤還有多久。<br><b>【跟實盤的差別】</b>系統跟回測一樣，用已收的 1 小時 K 判斷有沒有碰到上緣，所以成交紀錄會晚一點出現（那一小時收盤後約 1 分鐘），成交價記上緣、時間記那一小時的開始。實盤建議直接在上緣掛<b>條件單（觸價市價單）</b>，比回測更即時，但也可能遇到插針觸價後馬上回落；台北早上 8:00 前要平倉並撤掉沒成交的單。<br><b>【幣池】</b>成交額前 200 的加密幣（排除代幣化股票）。<br><br>⚠️ 觀察用，只記錄、不會自動下真單（實盤設定成「全部跟單」也不會帶到）。非投資建議。',
  },


  orderblockv2: {
    title: '太陽', load: loadOrderBlockV2, get: () => orderblockv2.value,
    help: "<b>☀️ 太陽｜多週期趨勢交易</b><br><br><b>策略說明</b><br>透過市場結構、價格區間與多週期走勢，尋找相對合適的交易機會。<br><br><b>【進場判斷】</b><br>• 等待價格回到關鍵區域。<br>• 觀察 K 線型態及市場反應。<br>• 確認趨勢與進場條件一致後才執行。<br>• 條件不符合時，保持觀望。<br><br><b>【交易管理】</b><br>• 每筆交易均設有風險控制。<br>• 依照行情發展分階段進行獲利了結。<br>• 達到階段目標後，適時調整風險保護。<br>• 當市場走勢不符合預期時，依照設定退出。<br><br><b>【週期設定】</b><br>• 支援 1H、4H 兩種觀察週期。<br>• 各週期獨立判斷與記錄。<br>• 同一幣種平倉後，需等待下一輪條件形成。<br><br>下單前務必確認倉位使用總本金「2%」<br>槓桿不超過「25-40x」<br><br>「此為幣種策略分享，不構成任何投資建議。」",
  },
}
const micro = computed(() => microMeta[mainTab.value] || null)
const microState = computed(() => (micro.value ? micro.value.get() : null))
async function loadPaper() {
  try {
    const [p, g, eo] = await Promise.all([
      authFetch('/api/paper'), authFetch('/api/gamble'), authFetch('/api/ema-only')
    ])
    if (p.ok) paper.value = await p.json()
    if (g.ok) gamble.value = await g.json()
    if (eo.ok) emaOnly.value = await eo.json()
  } catch (e) {
    /* paper is secondary */
  }
}
const book = computed(() =>
  mainTab.value === 'gamble' ? gamble.value
    : mainTab.value === 'emaonly' ? emaOnly.value
    : paper.value
)

// admin-only: force-close an open 銀河 trade at market (recorded as 逾時), then
// refresh the book. Pushes to TG + admin the same as an automatic close.
async function manualExit(t) {
  if (!(await askConfirm(`確定手動出場 ${t.coin}?將以現價結算並標記「逾時平倉」。`))) return
  try {
    const res = await authFetch('/api/admin/ema-close', {
      method: 'POST',
      headers: { 'Content-Type': 'application/json' },
      body: JSON.stringify({ id: t.id }),
    })
    if (!res.ok) { showToast((await res.text()).trim() || '出場失敗', 'err'); return }
    showToast('已手動出場（逾時結算）', 'ok')
    loadPaper()
  } catch (e) {
    showToast('出場失敗', 'err')
  }
}

// admin-only: download the current strategy book's full trade history as CSV
async function exportCSV() {
  const map = { paper: 'main', gamble: 'gamble', emaonly: 'emaonly' }
  const bookName = map[mainTab.value] || (mainTab.value.startsWith('pulsar') || mainTab.value === 'donchian' || mainTab.value === 'donchianv2' || mainTab.value === 'donchianv3' || mainTab.value === 'donchianv4' || mainTab.value === 'donchianv5' || mainTab.value === 'donchianv6' || mainTab.value === 'donchianv7' || mainTab.value === 'donchianv8' || mainTab.value === 'donchianv9' || mainTab.value === 'donchianv10' || mainTab.value === 'volbrk' ? mainTab.value : '') // 脈衝星家族、唐奇安(v2)、波動突破:分頁名 = book 名
  if (!bookName) return
  try {
    const res = await authFetch('/api/admin/export?book=' + bookName)
    if (!res.ok) { showToast('匯出失敗', 'err'); return }
    const blob = await res.blob()
    const url = URL.createObjectURL(blob)
    const a = document.createElement('a')
    a.href = url
    a.download = bookName + '-' + new Date().toISOString().slice(0, 19).replace(/[:T]/g, '') + '.csv'
    document.body.appendChild(a); a.click(); a.remove()
    URL.revokeObjectURL(url)
    showToast('CSV 已匯出', 'ok')
  } catch (e) { showToast('匯出失敗', 'err') }
}

// ---- time-window filter for the record pages (訊號紀錄 / 模擬倉 / 賭博單) ----
const timeWin = ref(0) // ms; 0 = all
const timePresets = [
  { label: '全部', ms: 0 },
  { label: '1h', ms: 3600e3 },
  { label: '24h', ms: 24 * 3600e3 },
  { label: '3日', ms: 3 * 24 * 3600e3 },
  { label: '7日', ms: 7 * 24 * 3600e3 },
]
function withinWin(iso) {
  if (!timeWin.value || !iso) return true
  return Date.now() - new Date(iso).getTime() <= timeWin.value
}
const scoreLogF = computed(() => scoreLog.value.filter((e) => withinWin(e.time)))
// filterBook:整理一個策略 state(open/closed)供顯示。進行中(open)是即時部位,一律全列;
// 已結束記錄與上方統計改由後端 /api/strat-history 提供(記錄=含本月共三個月、統計=全歷史),這裡不再依時間窗過濾。
function filterBook(b) {
  if (!b) return null
  const open = b.open || []
  const closed = b.closed || []
  let wins = 0, sum = 0, gW = 0, gL = 0, tp1 = 0, tp2 = 0, tp3 = 0
  for (const t of closed) {
    if (t.pnl_pct > 0) { wins++; gW += t.pnl_pct } else { gL += -t.pnl_pct }
    sum += t.pnl_pct
    if (t.legs >= 1) tp1++
    if (t.legs >= 2) tp2++
    if (t.legs >= 3) tp3++
  }
  const n = closed.length
  return {
    open,
    closed,
    market: b.market, // 銀河的大盤方向等附加欄位帶著走
    stats: {
      closed: n,
      wins,
      losses: n - wins,
      win_rate: n ? +((wins / n) * 100).toFixed(2) : 0,
      avg_pnl: n ? +(sum / n).toFixed(2) : 0,
      total_pnl: +sum.toFixed(2),
      // 賺賠比 = 平均獲利 ÷ 平均虧損(無虧損=99.99;無獲利=0)
      payoff: wins === 0 ? 0 : ((n - wins) > 0 && gL > 0 ? +((gW / wins) / (gL / (n - wins))).toFixed(2) : 99.99),
      multi_tp: !!(b.stats && b.stats.multi_tp),
      profit_factor: gL > 0 ? +(gW / gL).toFixed(2) : (gW > 0 ? 99.99 : 0),
      tp1, tp2, tp3,
    },
  }
}
const bookF = computed(() => filterBook(book.value))

// ---- 策略「已結束」+ 訊號紀錄:後端 DB 分頁(全歷史、依時間窗、統計於全篩選集聚合)----
const emptyStats = { closed: 0, win_rate: 0, avg_pnl: 0, total_pnl: 0, tp1: 0, tp2: 0, tp3: 0, multi_tp: false }
// 星軌/超新星/銀河(paperBook)的已結束歷史
const paperHist = ref({ rows: [], total: 0, pages: 1, page: 1, stats: { ...emptyStats } })
const paperPage = ref(1)
async function fetchPaperHist() {
  const b = curPaperBook.value
  if (!b) return
  try {
    const res = await authFetch(`/api/strat-history?book=${b}&win=${timeWin.value || 0}&page=${paperPage.value}&size=50`)
    if (res.ok) paperHist.value = await res.json()
  } catch (e) { /* secondary */ }
}
watch([curPaperBook, timeWin], () => { paperPage.value = 1; fetchPaperHist() })
watch(paperPage, fetchPaperHist)
// 訊號紀錄(score_events)的歷史
const scoreHist = ref({ rows: [], total: 0, pages: 1, page: 1 })
const scorePage = ref(1)
async function fetchScoreHist() {
  try {
    const res = await authFetch(`/api/scorelog-history?win=${timeWin.value || 0}&page=${scorePage.value}&size=50`)
    if (res.ok) scoreHist.value = await res.json()
  } catch (e) { /* secondary */ }
}
watch(timeWin, () => { scorePage.value = 1; fetchScoreHist() })
watch(scorePage, fetchScoreHist)

const scoreLog = ref([])
async function loadScoreLog() {
  try {
    const res = await authFetch('/api/scorelog')
    if (res.ok) scoreLog.value = await res.json()
  } catch (e) {
    /* secondary */
  }
}

const risk = ref(null)
async function loadRisk() {
  try {
    const res = await authFetch('/api/risk')
    if (res.ok) risk.value = await res.json()
  } catch (e) {
    /* secondary */
  }
}
const riskLabel = (r) => (r === 'risk-on' ? '風險偏好' : r === 'risk-off' ? '風險趨避' : '中性')

const eventList = ref([])
async function loadEvents() {
  try {
    const res = await authFetch('/api/events')
    if (res.ok) eventList.value = await res.json()
  } catch (e) {
    /* secondary */
  }
}
function evSoon(e) {
  if (e.released || !e.countdown) return false
  const h = e.countdown.includes('h') ? parseInt(e.countdown) : 0
  return h < 6 // highlight events firing within ~6h (minutes-only ⇒ h=0)
}


const upbitNotices = ref([])
async function loadUpbit() {
  try {
    const res = await authFetch('/api/upbit')
    if (res.ok) upbitNotices.value = await res.json()
  } catch (e) {
    /* secondary */
  }
}

const news = ref([])
async function loadNews() {
  try {
    const res = await authFetch('/api/news')
    if (res.ok) news.value = await res.json()
  } catch (e) {
    /* secondary */
  }
}

// Robinhood 上架 (public)
const robinhood = ref(null)
async function loadRobinhood() {
  try {
    const res = await authFetch('/api/robinhood')
    if (res.ok) robinhood.value = await res.json()
  } catch (e) {
    /* secondary */
  }
}
const robinhoodNew = computed(() => (robinhood.value ? robinhood.value.coins.filter((c) => c.new).length : 0))

// 大盤 AI 分析 (public, hourly)
const marketAI = ref(null)
async function loadMarketAI() {
  try {
    const res = await authFetch('/api/market-ai')
    if (res.ok) marketAI.value = await res.json()
  } catch (e) {
    /* secondary */
  }
}
const maiBody = computed(() => {
  if (!marketAI.value || !marketAI.value.text) return ''
  const i = marketAI.value.text.indexOf('\n')
  return i > 0 ? marketAI.value.text.slice(i + 1).trim() : marketAI.value.text
})

// 首頁「今日策略 · 表現前三名」:今日各策略平倉表現(依角色可見範圍,後端已過濾+取前三)
const stratToday = ref([])
async function loadStrategyToday() {
  try {
    const res = await authFetch('/api/strategy-today')
    if (res.ok) { const d = await res.json(); stratToday.value = (d && d.rows) || [] }
    else stratToday.value = []
  } catch (e) { stratToday.value = [] }
}
// 收益條寬度:相對本批最大絕對損益,至少留 8% 讓小值仍可見
const stratMaxAbs = computed(() => Math.max(0.0001, ...stratToday.value.map((s) => Math.abs(s.total_pnl))))
function stratBarW(pnl) { return Math.max(8, Math.round(Math.abs(pnl) / stratMaxAbs.value * 100)) }
function tierLabel(t) { return t === 'vip' ? 'VIP' : t === 'member' ? '會員' : t === 'admin' ? '管理' : '' }
// 前三名績效人人可見;點進策略頁才需權限 —— 沒權限就提示登入(而非硬跳進被擋的頁)
function openStrat(s) {
  if (canTab(s.tab)) { mainTab.value = s.tab; return }
  if (!authReady.value || role.value === 'public') { loginOpen.value = true; showToast('登入後即可查看「' + s.label + '」策略詳情', 'warn'); return }
  showToast('此策略需「' + tierLabel(s.tier) + '」以上權限', 'warn')
}

// 板塊強弱/輪動 (public, hourly)


const sr = ref(null)
const ema200 = ref(null)
async function loadEMA200() {
  fetchEMA200Hist()
  try {
    const res = await authFetch('/api/ema200')
    if (res.ok) ema200.value = await res.json()
  } catch (e) {
    /* secondary */
  }
}
// EMA200 穿越紀錄(ema200_events)的 DB 分頁,跟訊號紀錄 / 策略紀錄同一套時間範圍 + 每頁 50 筆
const ema200Hist = ref({ rows: [], total: 0, pages: 1, page: 1 })
const ema200Page = ref(1)
async function fetchEMA200Hist() {
  if (!canTab('ema200')) return
  try {
    const res = await authFetch(`/api/ema200-history?win=${timeWin.value || 0}&page=${ema200Page.value}&size=50`)
    if (res.ok) ema200Hist.value = await res.json()
  } catch (e) { /* secondary */ }
}
watch(timeWin, () => { if (mainTab.value === 'ema200') { ema200Page.value = 1; fetchEMA200Hist() } })
watch(ema200Page, fetchEMA200Hist)
// EMA200 卡片的狀態標籤:最新 4H 收盤剛穿越 → 醒目框;否則顯示幾小時前穿越、現在在上/下方
// 卡片分成「上穿 / 下穿」兩個內頁(依最近一次穿越的方向)
const ema200Dir = ref('up')
const ema200Cards = computed(() => (ema200.value?.rows || []).filter((c) => (c.cross_dir === 'up') === (ema200Dir.value === 'up')))
const ema200Count = (dir) => (ema200.value?.rows || []).filter((c) => (c.cross_dir === 'up') === (dir === 'up')).length
function ema200Tag(c) {
  const up = c.cross_dir === 'up'
  if (c.bars_since === 0) return up ? { txt: '📈 剛上穿', cls: 'long', card: 'broke' } : { txt: '📉 剛下穿', cls: 'short', card: 'broken' }
  const side = c.above ? '目前在上方' : '目前在下方'
  return { txt: `${c.bars_since * 4} 小時前${up ? '上穿' : '下穿'} · ${side}`, cls: c.above ? 'long' : 'short', card: '' }
}
async function loadSR() {
  try {
    const res = await authFetch('/api/sr')
    if (res.ok) sr.value = await res.json()
  } catch (e) {
    /* secondary */
  }
}
const srStatusMeta = {
  break_down: { txt: '🔻 跌破支撐', cls: 'short' },
  break_up: { txt: '🚀 突破壓力', cls: 'long' },
  range: { txt: '區間內', cls: 'neutral' },
}

// OI 儀表板排序:預設按「評分絕對值」由大到小(最強訊號在上)。點欄位標題可改排序,
// 再點一次切換升/降。數值欄降序優先、文字欄升序優先。
const boardSort = ref({ key: 'absScore', dir: 'desc' })
const BOARD_TEXT_KEYS = ['coin', 'bias', 'quality']
function sortBoard(key) {
  if (boardSort.value.key === key) {
    boardSort.value = { key, dir: boardSort.value.dir === 'desc' ? 'asc' : 'desc' }
  } else {
    boardSort.value = { key, dir: BOARD_TEXT_KEYS.includes(key) ? 'asc' : 'desc' }
  }
}
function boardArrow(key) {
  if (boardSort.value.key !== key) return ''
  return boardSort.value.dir === 'desc' ? ' ▼' : ' ▲'
}
const boardRows = computed(() => {
  const rows = Object.entries(board.value).map(([coin, v]) => ({ coin, ...v }))
  const { key, dir } = boardSort.value
  const val = (r) => {
    if (key === 'absScore') return Math.abs(r.score ?? 0)
    if (BOARD_TEXT_KEYS.includes(key)) return r[key] ?? ''
    return r[key] ?? 0
  }
  rows.sort((a, b) => {
    const av = val(a), bv = val(b)
    const cmp = typeof av === 'string' ? String(av).localeCompare(String(bv)) : av - bv
    return dir === 'asc' ? cmp : -cmp
  })
  return rows
})

// ---- BTC regime filter —— 已依需求停用:一律不過濾(保留 ref 與判斷式相容既有邏輯)----
const regimeFilter = ref(false)
const btcChg = computed(() => (home.value ? home.value.ticker.BTC.chg : 0))
const btcRegime = computed(() => (btcChg.value > 0 ? 'long' : btcChg.value < 0 ? 'short' : 'neutral'))
function regimeAllows(bias) {
  if (!regimeFilter.value) return true
  if (bias === 'long') return btcChg.value >= 0
  if (bias === 'short') return btcChg.value <= 0
  return true
}
// 大盤方向(BTC/ETH 1h EMA;兩者同向才明確)—— 首頁顯示 + 各策略「大盤過濾」同源
const marketDir = computed(() => (home.value ? home.value.market_dir : null))
const dirTxt = (d) => (d === 'long' ? '看漲 ▲' : d === 'short' ? '看跌 ▼' : '中性 —')
// ---- OI-contraction quality gate (OOS-validated: signals fire best while OI
// is contracting = exhaustion/unwind, not while new money is piling in) ----
const qualityFilter = ref(false) // 已依需求停用:一律不過濾
const boardOf = (coin) => board.value[coin] || null
function oiContracting(r) {
  return !!r && r.oi_chg_1h < 0
}
function fundingHot(r) {
  return !!r && Math.abs(r.funding_rate * 100) >= 0.0035
}
function isHighQuality(r) {
  return oiContracting(r) && fundingHot(r) // the strongest OOS bucket: both
}
function qualityAllows(r) {
  if (!qualityFilter.value) return true
  if (!r) return true // no board data yet → don't filter it out
  return r.oi_chg_1h < 0
}

const filteredLongRecs = computed(() => {
  if (!home.value || !regimeAllows('long')) return []
  return (home.value.long_recs || []).filter((r) => qualityAllows(boardOf(r.coin)))
})
const filteredShortRecs = computed(() => {
  if (!home.value || !regimeAllows('short')) return []
  return (home.value.short_recs || []).filter((r) => qualityAllows(boardOf(r.coin)))
})

// actionable entry signals: coins the scorer actually rates long/short
// (|score| >= 20), gated by BTC trend + OI contraction when filters are on.
const signals = computed(() =>
  boardRows.value.filter(
    (r) => (r.bias === 'long' || r.bias === 'short') && regimeAllows(r.bias) && qualityAllows(r)
  )
)

function strengthOf(score) {
  const b = Math.ceil(Math.abs(score) / 8)
  return Math.min(5, Math.max(1, b))
}

const market = computed(() => {
  if (!home.value) return []
  const m = [...home.value.market]
  if (marketSort.value === 'gainers') m.sort((a, b) => b.chg - a.chg)
  else if (marketSort.value === 'losers') m.sort((a, b) => a.chg - b.chg)
  // 'vol' already sorted by backend
  return m
})
// 市場熱力圖:依成交量排序取前 N(桌機 48、手機 24,免得磚塊被切成細條)。
const heatNarrow = ref(typeof window !== 'undefined' && window.innerWidth <= 640)
function onHeatResize() { heatNarrow.value = window.innerWidth <= 640 }
onMounted(() => window.addEventListener('resize', onHeatResize, { passive: true }))
onUnmounted(() => window.removeEventListener('resize', onHeatResize))
const heatTiles = computed(() => (home.value ? [...home.value.market].slice(0, heatNarrow.value ? 24 : 48) : []))
// squarified treemap:磚塊面積 ∝ 成交量,盡量接近方形。虛擬畫布 100×62,回傳各磚 %。
function squarify(values, W, H) {
  const total = values.reduce((a, b) => a + b, 0) || 1
  const areas = values.map((v) => (v / total) * (W * H))
  const rects = []
  let x = 0, y = 0, w = W, h = H, i = 0
  const worst = (row, side) => {
    const s = row.reduce((a, b) => a + b, 0), mx = Math.max(...row), mn = Math.min(...row)
    return Math.max((side * side * mx) / (s * s), (s * s) / (side * side * mn))
  }
  while (i < areas.length) {
    const side = Math.min(w, h)
    let row = [], best = Infinity, j = i
    while (j < areas.length) {
      const test = row.concat(areas[j])
      const wst = worst(test, side)
      if (row.length && wst > best) break
      row = test; best = wst; j++
    }
    const sum = row.reduce((a, b) => a + b, 0)
    if (w >= h) {
      const cw = sum / h; let cy = y
      for (const a of row) { const rh = a / cw; rects.push({ x, y: cy, w: cw, h: rh }); cy += rh }
      x += cw; w -= cw
    } else {
      const rh = sum / w; let cx = x
      for (const a of row) { const rw = a / rh; rects.push({ x: cx, y, w: rw, h: rh }); cx += rw }
      y += rh; h -= rh
    }
    i = j
  }
  return rects
}
const HEAT_H = 62 // 虛擬畫布高(寬固定 100),= 容器 aspect-ratio
const heatTree = computed(() => {
  const t = heatTiles.value
  if (!t.length) return []
  // 面積用 √成交量 阻尼:BTC/ETH 不會吃掉整版、小幣也不會被切成細條(更均衡好讀)。
  const rects = squarify(t.map((x) => Math.sqrt(Math.max(1, x.vol || 1))), 100, HEAT_H)
  return t.map((x, i) => ({ ...x, r: rects[i] || { x: 0, y: 0, w: 0, h: 0 } }))
})
// 磚塊定位 + 依漲跌上色(飽和度隨 |漲跌| 增強 —— 與原本相同的色彩判定)
function tileStyle(t, i) {
  const r = t.r
  const a = Math.min(0.82, 0.14 + Math.abs(t.chg) / 12)
  const c = t.chg >= 0 ? '55,214,138' : '255,92,108'
  return {
    left: r.x + '%', width: r.w + '%',
    top: (r.y / HEAT_H * 100) + '%', height: (r.h / HEAT_H * 100) + '%',
    background: `rgba(${c},${a})`, '--glow': c, '--i': i,
  }
}
// 字級隨磚塊寬度分級;太小者隱藏文字(靠色塊 + hover 提示)
function heatSize(r) { return r.w >= 16 ? 'big' : r.w >= 9 ? 'mid' : r.w >= 5 ? '' : r.w >= 3 ? 'sm' : 'tiny' }
function heatHot(chg) { return Math.abs(chg) >= 15 } // 極端漲跌 → 脈動光暈 + ▲▼

// ---- formatting helpers ----
// 止盈位相對進場的幅度。順著單子方向算,所以空單的止盈(價格更低)一樣是正數。
function fmtDur(ms) {
  if (!isFinite(ms) || ms < 0) return '-'
  const m = Math.floor(ms / 60000)
  if (m < 60) return m + 'm'
  const h = Math.floor(m / 60)
  if (h < 24) return h + 'h' + (m % 60 ? (m % 60) + 'm' : '')
  return Math.floor(h / 24) + 'd' + (h % 24) + 'h'
}
function holdMs(t) {
  const o = new Date(t.open_time).getTime()
  const e = t.close_time ? new Date(t.close_time).getTime() : Date.now()
  return e - o
}
// directional % from entry to a level (TP gain / SL loss), for the trade's side
function pnlAt(t, price) {
  if (!t.entry) return 0
  return t.dir === 'short' ? ((t.entry - price) / t.entry) * 100 : ((price - t.entry) / t.entry) * 100
}
function fmtFund(f) {
  if (f === undefined || f === null) return '—'
  return (f >= 0 ? '+' : '') + (f * 100).toFixed(4) + '%'
}
// live momentum light for an open position (from backend radar score + CVD)
const momMeta = {
  alive: { txt: '🟢 動能在', cls: 'mom-alive' },
  weak: { txt: '🟡 轉弱', cls: 'mom-weak' },
  dead: { txt: '🔴 熄火', cls: 'mom-dead' },
}
function momText(m) {
  return (momMeta[m] || {}).txt || '—'
}
function momClass(m) {
  return (momMeta[m] || {}).cls || ''
}
function medal(i) {
  return ['🥇', '🥈', '🥉'][i] || i + 1
}
function biasClass(b) {
  return b === 'long' ? 'long' : b === 'short' ? 'short' : 'neutral'
}

// ---- altcoin season gauge ----
const gaugeNeedle = computed(() => {
  const v = home.value ? home.value.alt_season.value : 50
  return -90 + (v / 100) * 180 // -90deg (left) .. +90deg (right)
})
const gaugeLabelClass = computed(() => {
  const v = home.value ? home.value.alt_season.value : 50
  if (v < 45) return 'short'
  if (v > 55) return 'long'
  return 'neutral'
})

// ---- detail drawer ----
const detail = ref(null)
const detailCoin = ref('')
const detailLoading = ref(false)
const detailError = ref('')
// 免費牆:非會員/非 VIP 開幣種明細,後端回 401/403 —— 不當成錯誤,改顯示「解鎖」面板。
const detailLocked = ref(false)

async function openDetail(coin) {
  detailCoin.value = coin
  detail.value = null
  detailError.value = ''
  detailLocked.value = false
  detailLoading.value = true
  try {
    const res = await authFetch('/api/coin/' + coin)
    if (res.status === 401 || res.status === 403) { detailLocked.value = true; return }
    if (!res.ok) throw new Error('HTTP ' + res.status)
    const d = await res.json()
    // 免費牆:未達會員時後端回 teaser(locked=true,只含 幣種/方向/評分),完整明細鎖住。
    if (d && d.locked) { detail.value = d; detailLocked.value = true; return }
    detail.value = d
  } catch (e) {
    detailError.value = String(e)
  } finally {
    detailLoading.value = false
  }
}
function closeDetail() {
  detailCoin.value = ''
  detail.value = null
  detailLocked.value = false
}
// 免費牆 CTA:公開身分先登入;已登入(會員)則導向「我的推廣」內的申請 VIP。
function unlockDetail() {
  closeDetail()
  if (role.value === 'public') loginOpen.value = true
  else openReferral()
}
const ratingDots = computed(() => {
  const r = detail.value ? detail.value.rating : 0
  return Array.from({ length: 10 }, (_, i) => i < r)
})
const headerBadge = computed(() => {
  if (!detail.value) return ''
  const r = detail.value.rating
  if (detail.value.bias === 'long') return '+' + r
  if (detail.value.bias === 'short') return '-' + r
  return String(r)
})
function rationaleTitle() {
  if (!detail.value) return '依據'
  if (detail.value.bias === 'long') return '做多依據'
  if (detail.value.bias === 'short') return '做空依據'
  return '觀察依據'
}
function toneClass(t) {
  return t === 'pos' ? 'long' : t === 'neg' ? 'short' : 'neutral'
}
function scoreClass(n) {
  return n > 0 ? 'long' : n < 0 ? 'short' : 'neutral'
}
// 幣種 modal:dirbar 5 格強度(rating 0..10 → 0..5)
const detailBars = computed(() => {
  const r = detail.value ? detail.value.rating : 0
  return Math.max(0, Math.min(5, Math.round(r / 2)))
})
// 多空比(帳戶):long% / short%
const detailLSR = computed(() => {
  const lp = detail.value && detail.value.stats ? detail.value.stats.long_pct : 0
  const sp = 100 - lp
  return sp > 0 ? (lp / sp).toFixed(2) : '—'
})

// load everything the current role is allowed to see (gated endpoints 403 quietly)
//
// ⚠️ 這裡以前有一行 `if (!authed.value) return` —— 那是全站還鎖在登入牆後面時的寫法。
// 首頁改成公開瀏覽之後,那行會讓「未登入訪客什麼資料都載不到」:排行、快訊、Upbit、
// 財經事件、Robinhood、文章全部空白,而且畫面停在「載入中…」看起來像還在載。
// 公開端點本來就允許匿名存取,受限的端點會自己回 403,不需要在這裡先擋一次。
function loadAll() {
  loadRanking()
  loadHome()
  loadRisk()
  loadEvents()
  loadUpbit()
  loadNews()
  loadRobinhood()
  loadMarketAI()
  loadStrategyToday()
  loadArticles()
  // 這裡的條件必須跟導覽列一樣用 canTab(),不能寫死 can('member')/can('vip') ——
  // 標籤顯示是後台可調的,載入卻寫死身分的話,把某個分頁調成公開之後訪客會「看得到
  // 標籤、點進去永遠是空的」,也就是設定與實際結果不一致。
  // 後端每個端點都有 gateTab 把關,所以這裡多打一次不會洩漏資料,最多就是拿到 403。
  if (canTab('oi')) loadBoard()
  if (canTab('radar')) loadRadar()
  if (canTab('signals')) fetchScoreHist()
  // 星軌/超新星/銀河 共用 /api/paper(靠 curPaperBook 切換),任一個看得到就要載
  if (canTab('paper') || canTab('gamble') || canTab('emaonly')) { loadPaper(); fetchPaperHist() }
  if (canTab('sr')) loadSR()
  if (canTab('ema200')) loadEMA200()
  if (canTab('conv')) loadConv()
  if (canTab('bollema')) loadBollema()
  if (canTab('pulsarv3')) loadPulsarV3()
  if (canTab('pulsarv12')) loadPulsarV12()
  if (canTab('pulsarv13')) loadPulsarV13()
  if (canTab('pulsarv14')) loadPulsarV14()
  if (canTab('donchian')) loadDonchian()
  if (canTab('donchianv2')) loadDonchianV2()
  if (canTab('donchianv3')) loadDonchianV3()
  if (canTab('donchianv4')) loadDonchianV4()
  if (canTab('donchianv5')) loadDonchianV5()
  if (canTab('donchianv6')) loadDonchianV6()
  if (canTab('donchianv7')) loadDonchianV7()
  if (canTab('donchianv8')) loadDonchianV8()
  if (canTab('donchianv9')) loadDonchianV9()
  if (canTab('donchianv10')) loadDonchianV10()
  if (canTab('volbrk')) loadVolBrk()
  if (canTab('orderblockv2')) loadOrderBlockV2()
  if (canTab('surge')) loadSurge()
  if (canTab('srmtf')) loadSRMTF()
  // 純管理功能:不在標籤權限的管轄範圍(tabMeta 裡是 locked),維持身分判斷
  if (can('admin')) {
    loadUsers()
    loadRefAdmin()
  }
}
// per-tick: re-verify the session (idle timeout / ban take effect within 15s),
// then refresh data. Also re-check whenever the user switches page (tab).
async function tick() {
  await loadMe()
  loadAll()
}

// ---- PWA: install + web push (Feature 5) ----
const deferredPrompt = ref(null)
const canInstall = ref(false)
const notifState = ref('') // '' | 'on' | 'denied' | 'unsupported'
function urlB64ToUint8Array(base64String) {
  const padding = '='.repeat((4 - (base64String.length % 4)) % 4)
  const b64 = (base64String + padding).replace(/-/g, '+').replace(/_/g, '/')
  const raw = atob(b64)
  const arr = new Uint8Array(raw.length)
  for (let i = 0; i < raw.length; i++) arr[i] = raw.charCodeAt(i)
  return arr
}
function sameKey(a, b) {
  if (!a || !b) return false
  const x = new Uint8Array(a)
  if (x.length !== b.length) return false
  for (let i = 0; i < x.length; i++) if (x[i] !== b[i]) return false
  return true
}
// ensurePush (re)creates the push subscription and re-registers it on the server.
// interactive=false: silent self-heal on load (only if permission already granted).
// interactive=true: user clicked 🔔 通知 — may prompt for permission.
async function ensurePush(interactive) {
  if (!('serviceWorker' in navigator) || !('PushManager' in window)) { notifState.value = 'unsupported'; return }
  let perm = Notification.permission
  if (perm === 'default') {
    if (!interactive) return // don't prompt during silent auto-sync
    perm = await Notification.requestPermission()
  }
  if (perm !== 'granted') { notifState.value = 'denied'; return }
  try {
    const reg = await navigator.serviceWorker.ready
    const res = await authFetch('/api/push/key')
    const { key } = await res.json()
    if (!key) { notifState.value = 'unsupported'; return }
    const appKey = urlB64ToUint8Array(key)
    let sub = await reg.pushManager.getSubscription()
    // resubscribe if none, or if the stored one used a different VAPID key
    if (!sub || !sameKey(sub.options.applicationServerKey, appKey)) {
      if (sub) { try { await sub.unsubscribe() } catch (e) {} }
      sub = await reg.pushManager.subscribe({ userVisibleOnly: true, applicationServerKey: appKey })
    }
    // always re-register with the server (idempotent upsert by endpoint)
    await authFetch('/api/push/subscribe', { method: 'POST', headers: { 'Content-Type': 'application/json' }, body: JSON.stringify(sub) })
    notifState.value = 'on'
  } catch (e) { if (interactive) notifState.value = 'denied' }
}
async function enableNotifications() { await ensurePush(true) }

// 推播項目自選(逐策略/逐項)。後端已依角色過濾清單並解析各 topic 的有效開關(t.on)。
const pushTopics = ref([]) // [{key,label,group,on}]
async function loadPushPrefs() {
  if (!can('member')) return
  try {
    const res = await authFetch('/api/push/prefs')
    if (res.ok) { pushTopics.value = (await res.json()).topics || [] }
  } catch (e) { /* secondary */ }
}
const pushStratTopics = computed(() => pushTopics.value.filter((t) => t.group === 'strategy'))
const pushMsgTopics = computed(() => pushTopics.value.filter((t) => t.group === 'message'))
async function togglePush(t) {
  t.on = !t.on
  try {
    await authFetch('/api/push/prefs', { method: 'PUT', headers: { 'Content-Type': 'application/json' }, body: JSON.stringify({ key: t.key, on: t.on }) })
  } catch (e) { t.on = !t.on /* 回滾 */ }
}
async function installApp() {
  if (!deferredPrompt.value) return
  deferredPrompt.value.prompt()
  await deferredPrompt.value.userChoice
  deferredPrompt.value = null
  canInstall.value = false
}

// tabs a push notification may deep-link to (from the ?tab= query on cold start
// or a SW postMessage when the app is already open).
const NAV_TABS = ['paper', 'gamble', 'emaonly', 'ranking', 'radar', 'signals', 'scorelog', 'sr', 'ema200', 'upbit', 'news', 'funding', 'unlock', 'robinhood', 'sectors', 'articles', 'conv', 'bollema', 'surge', 'pulsarv3', 'pulsarv12', 'pulsarv13', 'pulsarv14', 'donchian', 'donchianv2', 'donchianv3', 'donchianv4', 'donchianv5', 'donchianv6', 'donchianv7', 'donchianv8', 'donchianv9', 'donchianv10', 'volbrk', 'orderblockv2', 'srmtf', 'newsalpha', 'patterns', 'referral']
function gotoTab(t) { if (NAV_TABS.includes(t)) mainTab.value = t }

// ---- 網址 ↔ 分頁 雙向同步 ----
// mainTab 仍是畫面的唯一依據(27 個 `mainTab = 'x'` 的呼叫點都不用改),
// router 只負責把它反映到網址上,並讓深層連結/上一頁能還原分頁。
const route = useRoute()
const router = useRouter()
let syncing = false // 防止兩個 watch 互相觸發成迴圈

watch(() => route.params.tab, (t) => {
  let next = ROUTE_TABS.includes(t) ? t : 'home' // 根路徑 / = 總覽(home)
  if (next === 'scorelog') next = 'signals' // 訊號紀錄已併入「多空推薦」
  if (next === mainTab.value) return
  syncing = true
  mainTab.value = next
  syncing = false
}, { immediate: true })

watch(mainTab, (t) => {
  if (syncing) return
  const path = t === 'home' ? '/' : '/' + t
  if (route.path !== path) router.push(path)
})
let onVisibility = null
let onPageShow = null
let onDocClick = null
// keep an opened help bubble inside the viewport (mobile PWA: it can otherwise
// overflow off the right edge or bottom). Shift left / flip up as needed.
function positionHelpPop(help) {
  const pop = help.querySelector('.help-pop')
  if (!pop) return
  pop.style.left = '0'
  pop.style.right = 'auto'
  pop.style.top = '24px'
  pop.style.bottom = 'auto'
  requestAnimationFrame(() => {
    const m = 8
    const vw = window.innerWidth, vh = window.innerHeight
    const icon = help.getBoundingClientRect()
    let pr = pop.getBoundingClientRect()
    if (pr.right > vw - m) pop.style.left = -(pr.right - (vw - m)) + 'px' // overflow right → shift left
    pr = pop.getBoundingClientRect()
    if (pr.left < m) pop.style.left = (parseFloat(pop.style.left || '0') + (m - pr.left)) + 'px' // overflow left → nudge right
    if (icon.bottom + pr.height > vh - m && icon.top - pr.height > m) { // overflow bottom → flip above
      pop.style.top = 'auto'
      pop.style.bottom = '24px'
    }
  })
}

// 彈窗開著時鎖住背景(首頁)滾動,避免滑動穿透到底層、要重新點擊才滾得到彈窗內容。
const anyModalOpen = computed(() => !!(
  refShow.value || refRulesShow.value || vipShow.value || refOfShow.value ||
  loginOpen.value || pwModal.value || welcomeOpen.value || noticeShow.value ||
  proofView.value || artEdit.value || detailCoin.value
))
watch(anyModalOpen, (open) => {
  document.documentElement.classList.toggle('modal-lock', open)
})

let hiddenAt = 0
onMounted(async () => {
  // help popovers: click the ? to toggle, click anywhere else (or another ?) to
  // close — mobile :hover would otherwise stick open until a re-render.
  onDocClick = (e) => {
    if (e.target.closest('.help-pop')) return // tap inside the tooltip → keep open
    const help = e.target.closest('.help')
    document.querySelectorAll('.help.open').forEach((el) => { if (el !== help) el.classList.remove('open') })
    if (help) {
      help.classList.toggle('open')
      if (help.classList.contains('open')) positionHelpPop(help) // keep the bubble on-screen
    }
  }
  document.addEventListener('click', onDocClick)
  loadConfig()
  loadStratMeta() // 各策略類型標籤 + 風控警語
  // 這兩個都要等 —— loadAll() 現在用 canTab() 決定要載哪些資料,權限還沒到手就
  // 只能用備援值,剛被後台調過的分頁會空到下一輪 tick(15 秒)才補上。
  await Promise.all([loadTabPerms(), loadMe()])
  loadAll()
  if (authed.value) loadNotice().then(maybeShowNotice) // 返回用戶(帶 token)登入時的公告彈窗
  timer = setInterval(tick, 15000)
  // deep-link:分頁本身(/conv 或舊格式 /?tab=conv)已由 router 處理,這裡只管
  // 附加參數。注意不能再用 history.replaceState 清網址 —— 那會蓋掉 router 的狀態。
  const qs = new URLSearchParams(location.search)
  const qart = qs.get('article')
  if (qart) openArticleById(qart)
  // 推薦連結 /?referralCode=XXXX → 記在記憶體、自動切到註冊頁。URL 隨即清掉,所以
  // 重新整理/關閉頁面推薦碼就消失(用戶指定的行為)。
  const qref = qs.get('referralCode')
  if (qref && !authed.value) {
    pendingRef.value = qref.trim().toUpperCase()
    authTab.value = 'register'
  }
  if (qart || qref) router.replace({ path: route.path }) // 只清 query,保留分頁路徑
  // 戰場的 WS/動畫由 BattleField 元件自己起停,這裡不再插手
  // register service worker for PWA + push
  if ('serviceWorker' in navigator) {
    navigator.serviceWorker.register('/sw.js').catch(() => {})
    // app already open → SW tells us which tab (and article) the tapped notification wants
    navigator.serviceWorker.addEventListener('message', (e) => {
      if (e.data && e.data.type === 'nav') {
        gotoTab(e.data.tab)
        if (e.data.article) openArticleById(e.data.article)
      }
    })
  }
  // silent self-heal: if notifications were already granted, make sure this
  // device actually has a live subscription registered on the server.
  if (can('member')) ensurePush(false)
  window.addEventListener('beforeinstallprompt', (e) => {
    e.preventDefault()
    deferredPrompt.value = e
    canInstall.value = true
  })
  // PWA/tab resume: mobile browsers throttle background timers and may freeze or
  // discard a backgrounded standalone PWA — you return to a blank/stale screen.
  // On return to the foreground, re-sync immediately; after a long background,
  // reload to rebuild a clean state instead of risking the blank-resume screen.
  onVisibility = () => {
    if (document.visibilityState === 'hidden') { hiddenAt = Date.now(); return } // 戰場自己會停
    if (hiddenAt && Date.now() - hiddenAt > 30 * 60 * 1000) { location.reload(); return }
    tick()
  }
  document.addEventListener('visibilitychange', onVisibility)
  // restored from the back/forward cache → reload to get a clean, current page
  onPageShow = (e) => { if (e.persisted) location.reload() }
  window.addEventListener('pageshow', onPageShow)
})
onUnmounted(() => {
  clearInterval(timer)
  if (onVisibility) document.removeEventListener('visibilitychange', onVisibility)
  if (onPageShow) window.removeEventListener('pageshow', onPageShow)
  if (onDocClick) document.removeEventListener('click', onDocClick)
})
watch(mainTab, loadMe)

// keep the visible tab renderable: if a role change (a resume re-check, a ban,
// or a rotated token) drops the user below the current tab's requirement, fall
// back to the public ranking tab — so the content area can never land on a gated
// v-else-if branch that matches nothing and renders blank.
// 這份只是「後端還沒回來之前」的備援值,必須與後端 tabMeta 的預設一致。
// 真正生效的是 /api/tab-perms(後台可調),而且後端自己也會擋 —— 前端這層只決定畫面。
const TAB_MIN_ROLE_FALLBACK = {
  oi: 'member', signals: 'member', scorelog: 'member', radar: 'member',
  paper: 'vip', emaonly: 'vip',
  sr: 'vip', ema200: 'vip',
  admin: 'admin', referral: 'admin', conv: 'vip', pulsarv12: 'vip',
  gamble: 'admin', bollema: 'admin', surge: 'admin', pulsarv3: 'admin', pulsarv13: 'admin', pulsarv14: 'admin', donchian: 'admin', donchianv2: 'admin', donchianv3: 'admin', donchianv4: 'admin', donchianv5: 'admin', donchianv6: 'admin', donchianv7: 'admin', donchianv8: 'admin', donchianv9: 'admin', donchianv10: 'admin', volbrk: 'admin', orderblockv2: 'admin', srmtf: 'admin', polyscout: 'admin', newsalpha: 'admin', patterns: 'admin', walls: 'admin',
}
const tabPerms = ref({})
const tabKinds = ref({}) // tab → 'info' | 'signal'(後台可調,見 /api/tab-kinds)
async function loadTabPerms() {
  try {
    const [pr, kr] = await Promise.all([authFetch('/api/tab-perms'), authFetch('/api/tab-kinds')])
    if (pr.ok) tabPerms.value = await pr.json()
    if (kr.ok) tabKinds.value = await kr.json()
  } catch (e) {
    /* 拿不到就沿用備援值 */
  }
}
// 某分頁需要的最低身分
function tabNeed(tab) {
  return tabPerms.value[tab] || TAB_MIN_ROLE_FALLBACK[tab] || 'public'
}
// 某分頁的類型(資訊/訊號),後台優先,其次前端備援。
function kindOf(tab) {
  return tabKinds.value[tab] || TAB_KIND_FALLBACK[tab] || 'info'
}
// 目前身分能不能看某分頁
function canTab(tab) {
  return can(tabNeed(tab))
}
// 導覽點擊:能看就進去(並跑該頁的載入副作用);不能看就依身分處理:
//  · 未登入 → 開登入視窗
//  · 會員點 VIP「策略」頁 → 進去看免費牆 teaser(進行中持倉:幣種/入場價/方向)
//  · 會員點 VIP「資訊」頁(或其他)→ 直接跳「申請 VIP」modal
function navTo(tab, after) {
  if (canTab(tab)) { mainTab.value = tab; if (typeof after === 'function') after(); return }
  if (!authReady.value || role.value === 'public') {
    loginOpen.value = true
    showToast('登入後即可查看「' + (tabName(tab) || '此頁') + '」', 'warn')
    return
  }
  if (tabNeed(tab) === 'vip' && kindOf(tab) === 'signal') {
    mainTab.value = tab // 進頁 → 由 teaserView 顯示免費牆預覽(watch 會自動抓 teaser)
  } else {
    showToast('「' + (tabName(tab) || '此頁') + '」為 VIP 內容,升級後即可解鎖', 'warn')
    openReferral()
  }
}
// VIP 策略免費牆:目前分頁是「VIP 策略」但本人無權限 → 顯示 teaser(而非空白/硬擋)
const teaserView = computed(() => !canTab(mainTab.value) && tabNeed(mainTab.value) === 'vip' && kindOf(mainTab.value) === 'signal')
const stratTeaser = ref(null) // { book, open:[{coin,dir,entry}], count }
async function loadStratTeaser(tab) {
  stratTeaser.value = null
  try {
    const res = await authFetch('/api/strat-teaser?book=' + encodeURIComponent(tab))
    if (res.ok) stratTeaser.value = await res.json()
  } catch (e) { /* secondary */ }
}
// 進到(或深連到)VIP 策略免費牆時自動抓精簡預覽
watch([mainTab, teaserView], () => {
  if (teaserView.value && (!stratTeaser.value || stratTeaser.value.book !== mainTab.value)) loadStratTeaser(mainTab.value)
})
// 分頁中文名(給提示訊息用)
const TAB_NAMES = {
  ranking: '綜合排行', list: '幣種一覽', heatmap: '市場熱力圖', events: '財經事件', flow: '清算',
  capital: '資金流向', upbit: 'Upbit 公告', news: '市場快訊', funding: '資金費率', unlock: '代幣解鎖',
  sectors: '板塊強弱', robinhood: 'Robinhood', whales: '名人動向', articles: '文章專欄', oi: 'OI 儀表板', signals: '多空推薦',
  radar: '爆發雷達', scorelog: '訊號紀錄', paper: '星軌', gamble: '超新星', emaonly: '銀河', conv: '冥王星',
  sr: '支撐壓力', ema200: 'EMA200 穿越', bollema: '海王星', surge: '爆量脈搏', pulsarv3: '脈衝星v3',
  pulsarv12: '脈衝星', pulsarv13: '脈衝星v13', pulsarv14: '脈衝星v14', donchian: '唐奇安', donchianv2: '唐奇安v2', donchianv3: '唐奇安v3', donchianv4: '唐奇安v4', donchianv5: '唐奇安v5', donchianv6: '唐奇安v6', donchianv7: '唐奇安v7', donchianv8: '唐奇安v8', donchianv9: '唐奇安v9', donchianv10: '唐奇安v10', volbrk: '波動突破', orderblockv2: '太陽', srmtf: '反轉訊號', polyscout: '聰明錢共識', newsalpha: '消息雷達', patterns: '型態掃描', walls: '掛單牆',
}
function tabName(t) { return TAB_NAMES[t] || '' }
// 導覽列改為「身分 × 類型」二維:每個身分列(公開/會員/VIP)再拆資訊 / 訊號兩列。
// 使用者看得到自己身分「以下」的所有列;管理員專屬分頁(後台/推廣/管理員策略本)
// 集中在「管理」列,不分資訊/訊號。每格用 "tier:kind" 當 key,inGroup 解析。
const NAV_TIERS = [['public', '公開'], ['member', '會員'], ['vip', 'VIP']]
const NAV_GROUPS = computed(() => {
  const slots = []
  for (const [tier, tl] of NAV_TIERS) {
    slots.push([`${tier}:info`, `${tl}·資訊`])
    slots.push([`${tier}:signal`, tier === 'vip' ? 'VIP策略' : `${tl}·訊號`])
  }
  slots.push(['admin:*', '管理'])
  return slots
})
// 分頁類型的前端備援值(後端 /api/tab-kinds 拿不到時用)。'signal' = 訊號,其餘資訊。
const TAB_KIND_FALLBACK = {
  signals: 'signal', scorelog: 'signal', radar: 'signal',
  paper: 'signal', gamble: 'signal', emaonly: 'signal', conv: 'signal',
  bollema: 'signal', surge: 'signal', pulsarv3: 'signal', pulsarv12: 'signal', pulsarv13: 'signal', pulsarv14: 'signal', donchian: 'signal', donchianv2: 'signal', donchianv3: 'signal', donchianv4: 'signal', donchianv5: 'signal', donchianv6: 'signal', donchianv7: 'signal', donchianv8: 'signal', donchianv9: 'signal', donchianv10: 'signal', volbrk: 'signal', orderblockv2: 'signal', srmtf: 'signal', newsalpha: 'signal',
}
// 導覽列的顯示順序;分組是動態的,這裡只決定同一格內的先後。
// 注意:跟上面的 NAV_TABS 是兩回事 —— 那個是推播深連結的白名單,少了 admin/oi/list 等。
const NAV_ORDER = [
  'ranking', 'list', 'heatmap', 'events', 'flow', 'capital', 'upbit', 'news', 'funding', 'unlock', 'sectors', 'robinhood', 'whales', 'articles',
  'oi', 'signals', 'scorelog', 'radar',
  'paper', 'emaonly', 'conv', 'sr', 'ema200', 'pulsarv12',
  'admin', 'referral', 'polyscout', 'gamble', 'bollema', 'surge', 'pulsarv3', 'pulsarv13', 'pulsarv14', 'donchian', 'donchianv2', 'donchianv3', 'donchianv4', 'donchianv5', 'donchianv6', 'donchianv7', 'donchianv8', 'donchianv9', 'donchianv10', 'volbrk', 'orderblockv2', 'srmtf', 'newsalpha', 'patterns', 'walls',
]
// 這個標籤該不該出現在這一格:身分列與類型對得上就顯示。
// 公開/會員/VIP 三列「一律顯示」(不論目前身分能否進入)—— 未登入者也看得到會員/VIP
// 標籤,點進去才依身分跳提示(navTo)。管理列仍只有管理員看得到(不對外曝露後台)。
function inGroup(tab, slot) {
  const [tier, kind] = slot.split(':')
  if (tier === 'admin') return canTab(tab) && tabNeed(tab) === 'admin'
  return tabNeed(tab) === tier && kindOf(tab) === kind
}
// 整格都沒東西就連標題一起收掉
function groupHas(slot) {
  return NAV_ORDER.some((t) => inGroup(t, slot))
}
// 身分或權限設定變動時,若目前停留在看不到的分頁就退回公開首頁,
// 否則內容區會落在一個都不成立的 v-else-if 分支上、整片空白。
// 身分或權限設定變動時重新評估目前分頁。
//
// 這裡要以「網址」為準重新推導,不能只是把看不到的分頁踢回首頁 —— 因為登入狀態是
// 非同步解析的:深連 /admin 時,route 會先把 mainTab 設成 admin,但那一刻 role 還是
// public,若直接踢回 ranking,等 loadMe() 回來變成 admin 後也沒有東西會把它救回去,
// 使用者就莫名其妙停在首頁。
watch([role, tabPerms, authReady], () => {
  // 登入狀態還沒解析完就先不要動:深連 /admin 時 route 會先把 mainTab 設成 admin,
  // 但那一刻 role 仍是 public。若此時就踢回首頁,會連帶把網址改成 /,route 參數消失,
  // 等 loadMe() 回來也救不回去 —— 使用者就莫名其妙停在首頁。
  if (!authReady.value) return
  // 例外:會員深連/停留在 VIP 策略頁時保留(顯示免費牆 teaser),不踢回首頁。
  if (!canTab(mainTab.value) && !teaserView.value) mainTab.value = 'ranking'
})
</script>

<template>
  <!-- toast prompt -->
  <transition name="toastfade">
    <div v-if="toastMsg" class="toast" :class="toastType">{{ toastMsg }}</div>
  </transition>

  <!-- in-app 確認框(取代原生 confirm;手機/PWA 相容)。z-index 要壓過所有抽屜/彈窗 -->
  <div v-if="confirmBox" class="cfm-mask" @click.self="closeConfirm(false)">
    <div class="cfm-box">
      <p class="cfm-msg">{{ confirmBox.msg }}</p>
      <div class="cfm-btns">
        <button class="cfm-cancel" @click="closeConfirm(false)">取消</button>
        <button class="cfm-ok" :class="{ danger: confirmBox.danger }" @click="closeConfirm(true)">確定</button>
      </div>
    </div>
  </div>


  <!-- optimize:手機側欄抽屜遮罩 -->
  <div class="side-scrim" :class="{ on: sideOpen }" @click="sideOpen = false"></div>

  <!-- top bar -->
  <header class="topbar">
    <button class="side-burger" @click="sideOpen = !sideOpen" aria-label="選單">☰</button>
    <div class="tickers" v-if="home">
      <span class="tk"><b>BTC</b> {{ fmtPrice(home.ticker.BTC.price) }}
        <em :class="home.ticker.BTC.chg >= 0 ? 'long' : 'short'">{{ fmtPct(home.ticker.BTC.chg) }}</em></span>
      <span class="tk"><b>ETH</b> {{ fmtPrice(home.ticker.ETH.price) }}
        <em :class="home.ticker.ETH.chg >= 0 ? 'long' : 'short'">{{ fmtPct(home.ticker.ETH.chg) }}</em></span>
    </div>
    <div class="topmeta">
      <span v-if="error" class="err">{{ error }}</span>
      <span v-if="home" class="regime">BTC 趨勢
        <b :class="btcRegime">{{ btcRegime === 'long' ? '偏多' : btcRegime === 'short' ? '偏空' : '中性' }}</b>
      </span>
      <span v-if="role !== 'public'" class="userchip">
        <button class="namebtn" @click="openAccount" title="個人中心 · 通知/密碼/安裝在此設定">
          <span class="uc-av">{{ (username || '?').slice(0, 1).toUpperCase() }}</span>
          <span class="uc-name">{{ username }}</span>
          <em class="uc-role">{{ role }}</em>
        </button>
        <button class="regbtn uc-out" @click="logout" title="登出">登出</button>
      </span>
      <button v-else class="regbtn login" @click="loginOpen = true">登入</button>
      <span class="brand">JMCH趨勢羅盤</span>
    </div>
  </header>

  <!-- 修改密碼(自助)-->
  <div v-if="pwModal" class="overlay overlay-center" @click="pwModal = false">
    <div class="authcard authmodal" @click.stop>
      <button class="xbtn authx" @click="pwModal = false">✕</button>
      <h3 class="pwtitle">修改密碼</h3>
      <input :value="pwForm.old" @input="pwForm.old = sanitizePw($event.target.value)" class="authin" type="password" placeholder="目前密碼" autocomplete="current-password" />
      <input :value="pwForm.new1" @input="pwForm.new1 = sanitizePw($event.target.value)" class="authin" type="password" placeholder="新密碼(6–16 碼)" autocomplete="new-password" />
      <input :value="pwForm.new2" @input="pwForm.new2 = sanitizePw($event.target.value)" class="authin" type="password" placeholder="再次輸入新密碼" autocomplete="new-password" @keyup.enter="submitPw" />
      <button class="authbtn" :disabled="pwBusy" @click="submitPw">{{ pwBusy ? '更新中…' : '確認修改' }}</button>
      <div v-if="pwErr" class="autherr">{{ pwErr }}</div>
    </div>
  </div>

  <!-- 登入 / 註冊彈窗。首頁改為公開瀏覽後,這裡是進入會員/VIP 的唯一入口 ——
       原本這兩份表單住在全屏登入牆裡,牆拿掉後整組搬進來,不能只留登入。 -->
  <div v-if="loginOpen" class="overlay overlay-center" @click="closeAuthModal">
    <div class="authcard authmodal" @click.stop>
      <button class="xbtn authx" @click="closeAuthModal">✕</button>
      <img src="/logo.png" class="authlogo" alt="JMCH" />
      <p class="authslogan">Just MONEY Come Here</p>

      <div class="authtabs">
        <button :class="{ on: authTab === 'login' }" @click="authTab = 'login'; regErr = ''; regDone = ''">登入</button>
        <button :class="{ on: authTab === 'register' }" @click="authTab = 'register'; loginErr = ''">註冊</button>
      </div>

      <div v-if="authMsg" class="authnote">{{ authMsg }}</div>

      <template v-if="authTab === 'login'">
        <input :value="loginForm.u" @input="loginForm.u = sanitizeAcct($event.target.value)" class="authin" placeholder="帳號(4–16 英數)" autocomplete="username" @keyup.enter="doLogin" />
        <input :value="loginForm.p" @input="loginForm.p = sanitizePw($event.target.value)" class="authin" type="password" placeholder="密碼" autocomplete="current-password" @keyup.enter="doLogin" />
        <button class="authbtn" @click="doLogin">登入</button>
        <div v-if="loginErr" class="autherr">{{ loginErr }}</div>
      </template>

      <template v-else>
        <div class="regcond">
          <b>註冊條件</b>
          <span>① 使用我們推薦碼註冊的 Bitunix 帳戶</span>
          <span>② 填寫註冊帳號 UID 與 Email</span>
          <span>③ 送出後由管理員審核,通過即為會員</span>
        </div>
        <a class="bitunix-cta" href="https://www.bitunix.com/register?vipCode=jmch" target="_blank" rel="noopener">
          🚀 還沒有 Bitunix 帳戶?點此註冊(專屬推薦碼 jmch)
        </a>
        <input :value="regForm.u" @input="regForm.u = sanitizeAcct($event.target.value)" class="authin" placeholder="帳號(4–16 英文或數字)" />
        <input :value="regForm.p" @input="regForm.p = sanitizePw($event.target.value)" class="authin" type="password" placeholder="密碼(4–16,含大小寫+數字+特殊符號)" />
        <input v-model="regForm.uid" class="authin" placeholder="註冊帳號 UID" />
        <input v-model="regForm.email" class="authin" type="email" placeholder="Email" />
        <!-- 好友推薦碼:刻意不叫「推薦碼」,上面的 Bitunix vipCode 也叫推薦碼,兩者不同 -->
        <div v-if="pendingRef" class="refnote">🎁 已套用好友推薦碼 <b>{{ pendingRef }}</b><span>註冊完成後將自動綁定</span></div>
        <button class="authbtn" @click="doRegister">註冊</button>
        <div v-if="regErr" class="autherr">{{ regErr }}</div>
        <div v-if="regDone" class="authok">{{ regDone }}</div>
        <p class="authhint">註冊後為「審核中」狀態,需管理員審核通過才能登入。</p>
      </template>
    </div>
  </div>

  <!-- admin:某用戶的推廣名單(使用者管理/推廣管理 點名字開啟;帳號不遮罩) -->
  <div v-if="refOfShow" class="overlay" @click="refOfShow = false">
    <div class="refbox" @click.stop>
      <div class="refhead"><h3>👥 {{ refOfUser }} 的推廣名單</h3><button class="xbtn" @click="refOfShow = false">✕</button></div>
      <template v-if="refOfData">
        <div class="refstats">
          <div class="refstat"><div class="refsk">總推薦人數</div><div class="refsv">{{ refOfData.total }}</div></div>
          <div class="refstat"><div class="refsk">合格人數</div><div class="refsv ok">{{ refOfData.qualified }}</div></div>
          <div class="refstat"><div class="refsk">申請獎勵</div><div class="refsv">{{ refOfData.applied }} 次</div></div>
        </div>
        <div class="refcode"><span class="refk">推薦碼</span><b class="refcodev">{{ refOfData.code || '—' }}</b></div>
        <h4 class="refh4">推廣名單</h4>
        <div v-if="!refOfData.records.length" class="refempty">此用戶尚未推薦任何人</div>
        <!-- 唯讀:合格審核改到「推廣管理 → 會員推廣統計」最右邊(那裡看得到推薦人是誰) -->
        <div v-else class="reftable">
          <div v-for="(r, i) in refOfData.records" :key="i" class="refrow">
            <span class="refname">{{ r.username }}</span>
            <span class="tsmall">{{ r.status }}</span>
            <span :class="r.ok ? 'refok' : 'refpend'">{{ r.ok ? '✅ 合格' : '未達成' }}</span>
          </div>
        </div>
        <p class="refhint">合格審核請至「推廣管理 → 會員推廣統計」最右欄切換。</p>
      </template>
      <div v-else class="refempty">載入中…</div>
    </div>
  </div>

  <!-- 我的推廣 modal(點名字開啟) -->
  <div v-if="refShow" class="overlay refover" @click="refShow = false">
    <div class="refbox" @click.stop>
      <div class="refhead"><h3>🎁 我的推廣</h3><button class="xbtn" @click="refShow = false">✕</button></div>
      <!-- 規則入口:後端未發佈時 text 是空的,整個按鈕就不出現 -->
      <button v-if="refRules.text" class="rulesbtn" @click="refRulesShow = true">
        📜 推廣規則與獎勵制度<span class="rulesgo">查看 ›</span>
      </button>
      <!-- 申請 VIP:會員可申請;已是 VIP 顯示停用的「您已是VIP會員!」。已申請則顯示審核中/已通過 -->
      <template v-if="role === 'member'">
        <div v-if="vipStatus && vipStatus.status === 'pending'" class="vipnote pending">⭐ VIP 申請審核中…</div>
        <div v-else-if="vipStatus && vipStatus.status === 'approved'" class="vipnote ok">✅ VIP 申請已通過</div>
        <button v-else class="vipbtn" @click="vipShow = true">
          ⭐ 我已入金 300U,申請VIP<span class="rulesgo">{{ vipStatus && vipStatus.status === 'rejected' ? '(上次未通過,可重新申請)›' : '›' }}</span>
        </button>
      </template>
      <button v-else-if="role === 'vip'" class="vipbtn" disabled>✅ 您已是VIP會員!</button>
      <template v-if="refData">
        <!-- 1. 推薦碼 + 2. 網址 -->
        <div class="refcode">
          <span class="refk">我的推薦碼</span>
          <b class="refcodev">{{ refData.code || '—' }}</b>
          <button class="refcopy" @click="copyText(refData.code)">複製</button>
        </div>
        <div class="refurl">
          <span class="refk">推廣連結</span>
          <input class="refurlin" :value="refUrl" readonly @focus="$event.target.select()" />
          <button class="refcopy" @click="copyText(refUrl)">複製</button>
        </div>

        <!-- 4. 統計表(在推薦紀錄上方) -->
        <div class="refstats">
          <div class="refstat"><div class="refsk">總推薦人數</div><div class="refsv">{{ refData.total }}</div></div>
          <div class="refstat"><div class="refsk">合格人數</div><div class="refsv ok">{{ refData.qualified }}</div></div>
          <div class="refstat"><div class="refsk">已申請獎勵</div><div class="refsv">{{ refData.applied }} 次</div></div>
        </div>
        <div class="refapply">
          <!-- 兩種獎勵共用兌換額度,各消耗一次。按鈕開關與失敗原因都由後端算好帶下來,
               前端不重算規則,免得跟伺服器的判斷不一致。 -->
          <div class="refbtns">
            <button class="authbtn" :disabled="!refData.can_usdt || refBusy" @click="applyReward('usdt')">
              申請 {{ refData.usdt_amt }} USDT
            </button>
            <button class="authbtn merch" :disabled="!refData.can_merch || refBusy" @click="applyReward('merch')">
              申請 BITUNIX 周邊
              <span class="refstock" v-if="refData.merch_total > 0">剩 {{ refData.merch_left }}</span>
            </button>
          </div>
          <p v-if="refData.usdt_why" class="refwhy">30 USDT:{{ refData.usdt_why }}</p>
          <p v-if="refData.merch_why" class="refwhy">周邊:{{ refData.merch_why }}</p>
          <p class="refhint">
            每 {{ refData.per_tier }} 位合格受邀戶累積 1 次兌換額度(累計計算,不扣除)。
            額度可換 {{ refData.usdt_amt }} USDT,或在累積滿 {{ refData.merch_at }} 積分後換 1 組 BITUNIX 限量周邊(每人限一組,贈完為止)。
            本月已兌換 {{ refData.month_used }} / {{ refData.month_cap }} 次。合格與否由管理員審核。
          </p>
        </div>

        <!-- 我的申請紀錄 -->
        <template v-if="refData.rewards.length">
          <h4 class="refh4">申請紀錄</h4>
          <div class="reftable">
            <div v-for="w in refData.rewards" :key="w.id" class="refrow">
              <span>{{ w.kind === 'merch' ? '🎁 BITUNIX 周邊' : ('💵 ' + refData.usdt_amt + ' USDT') }}</span>
              <span class="tsmall">第 {{ w.tier }} 次 · 合格 {{ w.qualified }} 位</span>
              <span :class="w.status === 'approved' ? 'refok' : 'refpend'">{{ w.status === 'approved' ? '✅ 已通過' : '⏳ 審核中' }}</span>
            </div>
          </div>
        </template>

        <!-- 3. 我的推薦紀錄(帳號已於伺服器端遮罩) -->
        <h4 class="refh4">我的推薦紀錄</h4>
        <div v-if="!refData.records.length" class="refempty">還沒有人使用你的推薦碼</div>
        <div v-else class="reftable">
          <div v-for="(r, i) in refData.records" :key="i" class="refrow">
            <span class="refname">{{ r.username }}</span>
            <span class="tsmall">{{ fmtClock(r.created) }}</span>
            <span :class="r.ok ? 'refok' : 'refpend'">{{ r.ok ? '✅ 合格' : '未達成' }}</span>
          </div>
        </div>
      </template>
      <div v-else class="refempty">載入中…</div>
    </div>
  </div>

  <!-- 推廣規則 modal(疊在我的推廣之上;關掉它會回到推廣頁,不是整個關掉) -->
  <div v-if="refRulesShow" class="overlay rulesover" @click="refRulesShow = false">
    <div class="refbox" @click.stop>
      <div class="refhead">
        <h3>📜 {{ refRules.title || '推廣規則與獎勵制度' }}</h3>
        <button class="xbtn" @click="refRulesShow = false">✕</button>
      </div>
      <div class="rulesbody">
        <p v-for="(para, i) in refRuleParas" :key="i" class="rulespara">{{ para }}</p>
      </div>
    </div>
  </div>

  <!-- 申請 VIP modal(疊在我的推廣之上;較小、往下推,手機才點得到 ✕)-->
  <div v-if="vipShow" class="overlay vipover" @click="vipShow = false">
    <div class="vipbox" @click.stop>
      <div class="refhead"><h3>⭐ 申請 VIP</h3><button class="xbtn" @click="vipShow = false">✕</button></div>
      <p class="refhint"><b>入金證明</b>或<b>交易量證明</b>,至少上傳一張(兩張都上傳更快通過),送出後由管理員審核,通過即升級為 VIP。</p>
      <label class="authfile vipfile">
        <span>{{ vipDeposit ? '📎 ' + vipDeposit.name : '＋ 上傳「入金證明」' }}</span>
        <input type="file" accept="image/*,.heic,.heif" hidden @change="onVipFile($event, 'deposit')" />
      </label>
      <label class="authfile vipfile">
        <span>{{ vipVolume ? '📎 ' + vipVolume.name : '＋ 上傳「交易量證明」' }}</span>
        <input type="file" accept="image/*,.heic,.heif" hidden @change="onVipFile($event, 'volume')" />
      </label>
      <button class="authbtn" :disabled="vipBusy || (!vipDeposit && !vipVolume)" @click="submitVIP">送出申請</button>
    </div>
  </div>

  <!-- 登入成功 使用須知 modal -->
  <div v-if="welcomeOpen" class="overlay welcomeov" @click="welcomeOpen = false">
    <div class="welcomebox" @click.stop>
      <h3>📌 使用須知</h3>

      <div class="wc-sec">
        <div class="wc-title">👉 VIP會員續用資格</div>
        <p>根據申請進入的日期按月計算</p>
        <p>🌟 第一個月無限制使用</p>
        <p>🌟 第二個月開始享有三個月的交易額優惠</p>
        <p>➡️ 每月達成 <b>50 萬合約交易額</b> 即可計入下月續用</p>
      </div>

      <div class="wc-sec">
        <div class="wc-title">👉 加入主畫面・開啟通知</div>
        <p>網址打開,右下選擇「分享」即可加入「手機主畫面」</p>
        <p>打開書籤 ➡️ 畫面最上方開啟「通知📢」即可獲得即時訊號📶</p>
      </div>

      <div class="wc-sec">
        <div class="wc-title">👉 下單前必讀</div>
        <p>每種訊號請務必先熟知 <b>問號小泡泡 ?</b> 的建議提醒再下單</p>
        <p>交易有任何問題請私訊 IG 或加入社群詢問:</p>
        <p>📷 <a class="wc-link" href="https://www.instagram.com/jmch_crypto?igsh=NzJ0bTJ0b3VhdWdw&utm_source=qr" target="_blank" rel="noopener">JMCH|加密貨幣技術分析</a></p>
        <p>💬 <a class="wc-link" href="https://line.me/ti/g2/v_YR0Oqc-BHmRf1jXsfbNgvbO_GOm-FuRFZqdA?utm_source=invitation&utm_medium=link_copy&utm_campaign=default" target="_blank" rel="noopener">社群《Crypto JMCH》</a></p>
      </div>

      <button class="authbtn" @click="welcomeOpen = false">我知道了</button>
    </div>
  </div>

  <!-- 登入公告彈窗 (admin-set announcement) -->
  <div v-if="noticeShow && notice" class="overlay" @click="closeNotice">
    <div class="noticebox" @click.stop>
      <h3 class="nb-title">📢 {{ notice.title || '公告' }}</h3>
      <div class="nb-text">{{ notice.text }}</div>
      <label class="nb-dont"><input type="checkbox" v-model="noticeDont" /> 不再顯示此則</label>
      <button class="authbtn" @click="closeNotice">我知道了</button>
    </div>
  </div>

  <!-- 被帶崩/帶噴 預警 (only when elevated) -->
  <div v-if="risk && risk.push && risk.push.level !== '低'" class="ddbanner down" :class="risk.push.level === '高' ? 'lv-high' : 'lv-mid'">
    <b class="dd-lv">⚠️ 被帶崩風險:{{ risk.push.level }}</b>
    <span class="dd-why">{{ risk.push.reasons.join(' · ') }}</span>
    <span class="dd-act">{{ risk.push.action }}</span>
  </div>

  <!-- 美股/風險背景燈:只在「總覽」顯示(子頁不再重複整條市場列)-->
  <div v-if="risk && risk.items.length && mainTab === 'home'" class="riskbar" :class="risk.risk">
    <span class="rb-light" :class="risk.risk">●</span>
    <span class="rb-tag">美股風險:{{ riskLabel(risk.risk) }}</span>
    <span class="rb-items">
      <span v-for="it in risk.items" :key="it.name" class="rb-it">
        {{ it.name }} <b :class="(it.name === 'VIX' || it.name === '美元DXY' ? -it.chg_pct : it.chg_pct) >= 0 ? 'long' : 'short'">{{ it.chg_pct >= 0 ? '+' : '' }}{{ it.chg_pct }}%</b>
      </span>
    </span>
    <span class="rb-us" :class="{ hot: risk.high_impact }">
      🇺🇸 {{ risk.us_status }}<template v-if="risk.countdown"> · {{ risk.countdown }}</template>
      <template v-if="risk.high_impact"> · ⚠️高影響時段</template>
    </span>
    <span v-if="risk.events && risk.events.length" class="rb-events">
      <span v-for="e in risk.events.slice(0, 3)" :key="e.title + e.time" class="rb-ev" :class="{ released: e.released }">
        📅 {{ e.title }}
        <b v-if="e.released">實際 {{ e.actual || '—' }} / 預期 {{ e.forecast || '—' }}</b>
        <b v-else>{{ e.countdown }}</b>
      </span>
    </span>
    <span v-if="risk.risk_reasons.length" class="rb-reason">{{ risk.risk_reasons.join(' · ') }}</span>
    <span class="rb-note" title="風險時段提醒,非回測訊號;紐約盤+VIX高+美股弱時對多單保守">ⓘ 背景燈</span>
  </div>

  <div class="wrap">
    <!-- 總覽:整區只在「總覽」分頁顯示,不再常駐每個子頁上方(側欄為 fixed,不影響此內容流)-->
    <template v-if="mainTab === 'home'">
    <!-- optimize:首頁依 mock(homeA2opt)重排 —— ROW1 大盤方向 | 多空推薦 top-3 -->
    <div class="topgrid" v-if="marketDir || home">
      <!-- 大盤方向:BTC/ETH 1h EMA;兩者同向才明確(策略可在後台開「大盤過濾」順此方向進場) -->
      <div v-if="marketDir" class="mkt-bias mkt-home mkt-col">
        <span class="mkt-label">大盤方向<span class="help" tabindex="0">?<span class="help-pop">BTC 與 ETH 的 <b>1 小時 EMA 趨勢</b>(EMA5/20/50)。<b>兩者同向</b>才算明確(看漲/看跌),否則視為中性。策略若在後台開啟「<b>大盤過濾</b>」,大盤明確時只允許順大盤方向進場;中性或分歧時照策略自己。</span></span></span>
        <span class="mkt-chip mkt-main" :class="marketDir.dir === 'neutral' ? 'na' : marketDir.dir">
          <b class="mkt-coin">綜合</b><span class="mkt-dir">{{ dirTxt(marketDir.dir) }}</span>
        </span>
        <span class="mkt-chip" :class="marketDir.btc === 'neutral' ? 'na' : marketDir.btc">
          <b class="mkt-coin">BTC</b><span class="mkt-dir">{{ dirTxt(marketDir.btc) }}</span>
        </span>
        <span class="mkt-chip" :class="marketDir.eth === 'neutral' ? 'na' : marketDir.eth">
          <b class="mkt-coin">ETH</b><span class="mkt-dir">{{ dirTxt(marketDir.eth) }}</span>
        </span>
      </div>

      <!-- 多空推薦(順 BTC 趨勢):做多 / 做空 各 top-3(點擊看明細) -->
      <section class="card recbox" v-if="home">
        <p class="eyebrow">多空推薦 · 順 BTC 趨勢</p>
        <div class="rrows">
          <div class="rrcol">
            <div class="rc-hd"><span class="led long"></span>做多</div>
            <button v-for="(r, i) in filteredLongRecs.slice(0, 3)" :key="r.coin" class="rrow" :class="{ feat: r.featured }" @click="openDetail(r.coin)">
              <span class="reccoin">
                <i class="medal">{{ medal(i) }}</i>{{ r.coin }}
                <em v-if="isHighQuality(boardOf(r.coin))" class="qtag hq" title="OI 收縮 + 費率極端(樣本外最佳組)">★優質</em>
                <em v-else-if="oiContracting(boardOf(r.coin))" class="qtag good" title="OI 收縮(衰竭/平倉,訊號較可靠)">OI↓</em>
                <em v-else class="qtag warn" title="OI 擴張(新倉湧入,追高風險)">OI↑</em>
              </span>
              <span class="bars"><i v-for="n in 5" :key="n" class="bar" :class="{ long: n <= r.strength }"></i></span>
              <span class="recchg" :class="r.chg >= 0 ? 'long' : 'short'">{{ fmtPct(r.chg) }}</span>
            </button>
            <p v-if="!filteredLongRecs.length" class="rec-empty">{{ regimeFilter && btcChg < 0 ? 'BTC 偏空 · 已過濾' : '目前無做多訊號' }}</p>
          </div>
          <div class="rrcol">
            <div class="rc-hd"><span class="led short"></span>做空</div>
            <button v-for="(r, i) in filteredShortRecs.slice(0, 3)" :key="r.coin" class="rrow" :class="{ feat: r.featured }" @click="openDetail(r.coin)">
              <span class="reccoin">
                <i class="medal">{{ medal(i) }}</i>{{ r.coin }}
                <em v-if="isHighQuality(boardOf(r.coin))" class="qtag hq" title="OI 收縮 + 費率極端(樣本外最佳組)">★優質</em>
                <em v-else-if="oiContracting(boardOf(r.coin))" class="qtag good" title="OI 收縮(衰竭/平倉,訊號較可靠)">OI↓</em>
                <em v-else class="qtag warn" title="OI 擴張(新倉湧入,追高風險)">OI↑</em>
              </span>
              <span class="bars"><i v-for="n in 5" :key="n" class="bar" :class="{ short: n <= r.strength }"></i></span>
              <span class="recchg" :class="r.chg >= 0 ? 'long' : 'short'">{{ fmtPct(r.chg) }}</span>
            </button>
            <p v-if="!filteredShortRecs.length" class="rec-empty">{{ regimeFilter && btcChg > 0 ? 'BTC 偏多 · 已過濾' : '目前無做空訊號' }}</p>
          </div>
        </div>
      </section>
    </div>

    <!-- HERO 帶:多空交戰 | 山寨季指數 -->
    <div class="home-hero">
      <BattleField />
      <section class="card gauge" v-if="home">
        <div class="gauge-title">山寨季指數</div>
        <svg viewBox="0 0 200 120" class="gsvg">
          <path d="M20 110 A80 80 0 0 1 180 110" fill="none" stroke="#23262d" stroke-width="14" stroke-linecap="round" />
          <path d="M20 110 A80 80 0 0 1 180 110" fill="none" stroke="url(#gg)" stroke-width="14" stroke-linecap="round"
            :stroke-dasharray="251.2" :stroke-dashoffset="251.2 * (1 - (home.alt_season.value / 100))" />
          <defs>
            <linearGradient id="gg" x1="0" y1="0" x2="1" y2="0">
              <stop offset="0%" stop-color="#ff5c5c" />
              <stop offset="50%" stop-color="#e0b341" />
              <stop offset="100%" stop-color="#2ec26b" />
            </linearGradient>
          </defs>
          <line x1="100" y1="110" x2="100" y2="42" stroke="#e8eaed" stroke-width="3" stroke-linecap="round"
            :transform="`rotate(${gaugeNeedle} 100 110)`" />
          <circle cx="100" cy="110" r="6" fill="#e8eaed" />
        </svg>
        <div class="gauge-val">{{ home.alt_season.value }}</div>
        <div class="gauge-label" :class="gaugeLabelClass">{{ home.alt_season.label }}</div>
        <div class="gauge-prev" v-if="home.alt_season.prev">
          昨日 {{ home.alt_season.prev }}
          <em :class="home.alt_season.value - home.alt_season.prev >= 0 ? 'long' : 'short'">
            ({{ home.alt_season.value - home.alt_season.prev >= 0 ? '+' : '' }}{{ home.alt_season.value - home.alt_season.prev }})
          </em>
        </div>
        <div class="gauge-zones">
          <span class="short">BTC季</span><span>偏BTC</span><span class="neutral">中性</span><span>偏山寨</span><span class="long">山寨季</span>
        </div>
      </section>
    </div>

    <!-- 整點大盤分析 (live message) -->
    <div v-if="marketAI && marketAI.text" class="mai-live">
      <div class="mai-live-top">
        <span class="mai-live-title"><span class="mai-dot"></span>整點大盤分析</span>
        <span class="mai-live-time" v-if="marketAI.updated_at">{{ fundClock(new Date(marketAI.updated_at).getTime()) }} 更新 · 每小時更新</span>
      </div>
      <div class="mai-live-summary">{{ marketAI.summary }}</div>
      <div class="mai-live-body">{{ maiBody }}</div>
    </div>

    <!-- 今日策略 · 表現前三名:今日各策略平倉表現(後端依角色可見範圍過濾+取前三) -->
    <section class="card stratrank" v-if="home">
      <div class="mai-live-top">
        <span class="mai-live-title"><span class="mai-dot gold"></span>今日策略 · 表現前三名</span>
        <span class="mai-live-time">以平倉為主 · 全策略排名</span>
      </div>
      <template v-if="stratToday.length">
        <div class="cmp-cols"><span>策略</span><span>今日收益(平倉)</span><span class="r">收益</span><span class="r">勝率</span><span class="r">平倉</span></div>
        <button v-for="(s, i) in stratToday" :key="s.tab" class="cmprow" :class="{ locked: !canTab(s.tab) }" @click="openStrat(s)">
          <span class="snm"><i class="medal">{{ medal(i) }}</i>{{ s.label }}<em v-if="tierLabel(s.tier)" class="tier" :class="s.tier">{{ tierLabel(s.tier) }}</em><i v-if="!canTab(s.tab)" class="lock" title="進入此策略頁需權限">🔒</i></span>
          <div class="bararea"><span class="track"></span><span class="fill" :class="{ neg: s.total_pnl < 0 }" :style="{ width: stratBarW(s.total_pnl) + '%' }"></span></div>
          <span class="r cmp-pnl" :class="s.total_pnl >= 0 ? 'long' : 'short'">{{ s.total_pnl >= 0 ? '+' : '' }}{{ s.total_pnl }}%</span>
          <span class="r">{{ Math.round(s.win_rate) }}%</span>
          <span class="r">{{ s.closed }}</span>
        </button>
      </template>
      <div v-else class="cmp-empty">今日尚無已平倉的策略訊號 · 各策略完整明細與進行中訊號請見左側「策略」分頁</div>
      <p class="bt-note">僅計今日已平倉訊號 · 績效公開,進入策略頁需對應權限 · ⚠️ 非投資建議</p>
    </section>
    </template>
    <!-- /總覽 -->

    <!-- nav -->
    <nav class="mainnav" :class="{ 'side-open': sideOpen }" @click="sideOpen = false">
      <!-- 品牌:logo + 站名(取代原本純文字的 ::before) -->
      <div class="nav-brand" @click.stop="mainTab = 'home'; sideOpen = false">
        <img :src="logoUrl" class="nav-brand-logo" alt="JMCH" />
        <span class="nav-brand-name">JMCH趨勢羅盤</span>
      </div>
      <!-- 總覽:固定在最上面,不走身分分組;點它回到市場總覽頁 -->
      <div class="navrow">
        <span class="navgroup">首頁</span>
        <div class="navbtns"><button :class="{ active: mainTab === 'home' }" @click="mainTab = 'home'">總覽</button></div>
      </div>
      <!-- 分組是動態的:每顆鈕出現在「它自己被設定的身分組」那一列(inGroup),
           所以後台把某頁調成 VIP,它就會從公開列移到 VIP 列。整列空了連標題一起收掉。
           四列都會走完整份按鈕清單,只是各自只顯示屬於自己那組的 —— 這樣按鈕的
           徽章與 click 行為只需要維護一份。 -->
      <template v-for="grp in NAV_GROUPS" :key="grp[0]">
      <div class="navrow" v-if="groupHas(grp[0])">
        <span class="navgroup">{{ grp[1] }}</span>
        <div class="navbtns">
          <button v-if="inGroup('ranking', grp[0])" :class="{ active: mainTab === 'ranking', lk: !canTab('ranking') }" @click="navTo('ranking')">綜合排行<i v-if="!canTab('ranking')" class="navlk">🔒</i></button>
          <button v-if="inGroup('list', grp[0])" :class="{ active: mainTab === 'list', lk: !canTab('list') }" @click="navTo('list')">幣種一覽<i v-if="!canTab('list')" class="navlk">🔒</i></button>
          <button v-if="inGroup('heatmap', grp[0])" :class="{ active: mainTab === 'heatmap', lk: !canTab('heatmap') }" @click="navTo('heatmap')">市場熱力圖<i v-if="!canTab('heatmap')" class="navlk">🔒</i></button>
          <button v-if="inGroup('events', grp[0])" :class="{ active: mainTab === 'events', lk: !canTab('events') }" @click="navTo('events')">
            財經事件<em v-if="eventList.filter((e) => !e.released).length" class="navbadge">{{ eventList.filter((e) => !e.released).length }}</em><i v-if="!canTab('events')" class="navlk">🔒</i>
          </button>
          <button v-if="inGroup('flow', grp[0])" :class="{ active: mainTab === 'flow', lk: !canTab('flow') }" @click="navTo('flow')">清算<i v-if="!canTab('flow')" class="navlk">🔒</i></button>
          <button v-if="inGroup('capital', grp[0])" :class="{ active: mainTab === 'capital', lk: !canTab('capital') }" @click="navTo('capital')">資金流向<i v-if="!canTab('capital')" class="navlk">🔒</i></button>
          <button v-if="inGroup('upbit', grp[0])" :class="{ active: mainTab === 'upbit', lk: !canTab('upbit') }" @click="navTo('upbit')">
            Upbit 公告<em v-if="upbitNotices.length" class="navbadge">{{ upbitNotices.length }}</em><i v-if="!canTab('upbit')" class="navlk">🔒</i>
          </button>
          <button v-if="inGroup('news', grp[0])" :class="{ active: mainTab === 'news', lk: !canTab('news') }" @click="navTo('news', loadNews)">
            市場快訊<em v-if="news.length" class="navbadge">{{ news.length }}</em><i v-if="!canTab('news')" class="navlk">🔒</i>
          </button>
          <button v-if="inGroup('funding', grp[0])" :class="{ active: mainTab === 'funding', lk: !canTab('funding') }" @click="navTo('funding')">資金費率<i v-if="!canTab('funding')" class="navlk">🔒</i></button>
          <button v-if="inGroup('unlock', grp[0])" :class="{ active: mainTab === 'unlock', lk: !canTab('unlock') }" @click="navTo('unlock')">代幣解鎖<i v-if="!canTab('unlock')" class="navlk">🔒</i></button>
          <button v-if="inGroup('sectors', grp[0])" :class="{ active: mainTab === 'sectors', lk: !canTab('sectors') }" @click="navTo('sectors')">板塊強弱<i v-if="!canTab('sectors')" class="navlk">🔒</i></button>
          <button v-if="inGroup('robinhood', grp[0])" :class="{ active: mainTab === 'robinhood', lk: !canTab('robinhood') }" @click="navTo('robinhood', loadRobinhood)">
            Robinhood<em v-if="robinhoodNew" class="navbadge">{{ robinhoodNew }}</em><i v-if="!canTab('robinhood')" class="navlk">🔒</i>
          </button>
          <button v-if="inGroup('whales', grp[0])" :class="{ active: mainTab === 'whales', lk: !canTab('whales') }" @click="navTo('whales')">名人動向<i v-if="!canTab('whales')" class="navlk">🔒</i></button>
          <button v-if="inGroup('articles', grp[0])" :class="{ active: mainTab === 'articles', lk: !canTab('articles') }" @click="navTo('articles', () => { articleView = null })">
            文章專欄<em v-if="articles.length" class="navbadge">{{ articles.length }}</em><i v-if="!canTab('articles')" class="navlk">🔒</i>
          </button>
          <button v-if="inGroup('oi', grp[0])" :class="{ active: mainTab === 'oi', lk: !canTab('oi') }" @click="navTo('oi')">OI 儀表板<i v-if="!canTab('oi')" class="navlk">🔒</i></button>
          <button v-if="inGroup('signals', grp[0])" :class="{ active: mainTab === 'signals', lk: !canTab('signals') }" @click="navTo('signals', fetchScoreHist)">
            多空推薦<em v-if="signals.length" class="navbadge">{{ signals.length }}</em><i v-if="!canTab('signals')" class="navlk">🔒</i>
          </button>
          <button v-if="inGroup('radar', grp[0])" :class="{ active: mainTab === 'radar', lk: !canTab('radar') }" @click="navTo('radar')">爆發雷達<i v-if="!canTab('radar')" class="navlk">🔒</i></button>
          <button v-if="inGroup('paper', grp[0])" :class="{ active: mainTab === 'paper', lk: !canTab('paper') }" @click="navTo('paper')">
            星軌<em v-if="paper && paper.open.length" class="navbadge">{{ paper.open.length }}</em><i v-if="!canTab('paper')" class="navlk">🔒</i>
          </button>
          <button v-if="inGroup('gamble', grp[0])" :class="{ active: mainTab === 'gamble', lk: !canTab('gamble') }" @click="navTo('gamble')">
            超新星<em v-if="gamble && gamble.open.length" class="navbadge">{{ gamble.open.length }}</em><i v-if="!canTab('gamble')" class="navlk">🔒</i>
          </button>
          <button v-if="inGroup('emaonly', grp[0])" :class="{ active: mainTab === 'emaonly', lk: !canTab('emaonly') }" @click="navTo('emaonly')">
            銀河<em v-if="emaOnly && emaOnly.open.length" class="navbadge">{{ emaOnly.open.length }}</em><i v-if="!canTab('emaonly')" class="navlk">🔒</i>
          </button>
          <button v-if="inGroup('conv', grp[0])" :class="{ active: mainTab === 'conv', lk: !canTab('conv') }" @click="navTo('conv', loadConv)">
            冥王星<em v-if="conv && conv.open.length" class="navbadge">{{ conv.open.length }}</em><i v-if="!canTab('conv')" class="navlk">🔒</i>
          </button>
          <button v-if="inGroup('sr', grp[0])" :class="{ active: mainTab === 'sr', lk: !canTab('sr') }" @click="navTo('sr', loadSR)">支撐壓力<i v-if="!canTab('sr')" class="navlk">🔒</i></button>
          <button v-if="inGroup('ema200', grp[0])" :class="{ active: mainTab === 'ema200', lk: !canTab('ema200') }" @click="navTo('ema200', loadEMA200)">EMA200 穿越<i v-if="!canTab('ema200')" class="navlk">🔒</i></button>
          <button v-if="inGroup('admin', grp[0])" :class="{ active: mainTab === 'admin' }" @click="navTo('admin', () => { loadUsers(); loadNotice() })">
            後台<em v-if="users.length" class="navbadge">{{ users.length }}</em>
          </button>
          <button v-if="inGroup('referral', grp[0])" :class="{ active: mainTab === 'referral' }" @click="navTo('referral', loadRefAdmin)">
            推廣管理<em v-if="refAdmin && refAdmin.pending" class="navbadge">{{ refAdmin.pending }}</em>
          </button>
          <button v-if="inGroup('bollema', grp[0])" :class="{ active: mainTab === 'bollema', lk: !canTab('bollema') }" @click="navTo('bollema', loadBollema)">
            海王星<em v-if="bollema && bollema.open.length" class="navbadge">{{ bollema.open.length }}</em><i v-if="!canTab('bollema')" class="navlk">🔒</i>
          </button>
          <button v-if="inGroup('surge', grp[0])" :class="{ active: mainTab === 'surge', lk: !canTab('surge') }" @click="navTo('surge', loadSurge)">
            爆量脈搏<em v-if="surge && surge.length" class="navbadge">{{ surge.length }}</em><i v-if="!canTab('surge')" class="navlk">🔒</i>
          </button>
          <button v-if="inGroup('pulsarv3', grp[0])" :class="{ active: mainTab === 'pulsarv3', lk: !canTab('pulsarv3') }" @click="navTo('pulsarv3', loadPulsarV3)">
            脈衝星v3<em v-if="pulsarv3 && pulsarv3.open.length" class="navbadge">{{ pulsarv3.open.length }}</em><i v-if="!canTab('pulsarv3')" class="navlk">🔒</i>
          </button>
          <button v-if="inGroup('pulsarv12', grp[0])" :class="{ active: mainTab === 'pulsarv12', lk: !canTab('pulsarv12') }" @click="navTo('pulsarv12', loadPulsarV12)">
            脈衝星<em v-if="pulsarv12 && pulsarv12.open.length" class="navbadge">{{ pulsarv12.open.length }}</em><i v-if="!canTab('pulsarv12')" class="navlk">🔒</i>
          </button>
          <button v-if="inGroup('pulsarv13', grp[0])" :class="{ active: mainTab === 'pulsarv13', lk: !canTab('pulsarv13') }" @click="navTo('pulsarv13', loadPulsarV13)">
            脈衝星v13<em v-if="pulsarv13 && pulsarv13.open.length" class="navbadge">{{ pulsarv13.open.length }}</em><i v-if="!canTab('pulsarv13')" class="navlk">🔒</i>
          </button>
          <button v-if="inGroup('pulsarv14', grp[0])" :class="{ active: mainTab === 'pulsarv14', lk: !canTab('pulsarv14') }" @click="navTo('pulsarv14', loadPulsarV14)">
            脈衝星v14<em v-if="pulsarv14 && pulsarv14.open.length" class="navbadge">{{ pulsarv14.open.length }}</em><i v-if="!canTab('pulsarv14')" class="navlk">🔒</i>
          </button>
          <button v-if="inGroup('donchian', grp[0])" :class="{ active: mainTab === 'donchian', lk: !canTab('donchian') }" @click="navTo('donchian', loadDonchian)">
            唐奇安<em v-if="donchian && donchian.open.length" class="navbadge">{{ donchian.open.length }}</em><i v-if="!canTab('donchian')" class="navlk">🔒</i>
          </button>
          <button v-if="inGroup('donchianv2', grp[0])" :class="{ active: mainTab === 'donchianv2', lk: !canTab('donchianv2') }" @click="navTo('donchianv2', loadDonchianV2)">
            唐奇安v2<em v-if="donchianv2 && donchianv2.open.length" class="navbadge">{{ donchianv2.open.length }}</em><i v-if="!canTab('donchianv2')" class="navlk">🔒</i>
          </button>
          <button v-if="inGroup('donchianv3', grp[0])" :class="{ active: mainTab === 'donchianv3', lk: !canTab('donchianv3') }" @click="navTo('donchianv3', loadDonchianV3)">
            唐奇安v3<em v-if="donchianv3 && donchianv3.open.length" class="navbadge">{{ donchianv3.open.length }}</em><i v-if="!canTab('donchianv3')" class="navlk">🔒</i>
          </button>
          <button v-if="inGroup('donchianv4', grp[0])" :class="{ active: mainTab === 'donchianv4', lk: !canTab('donchianv4') }" @click="navTo('donchianv4', loadDonchianV4)">
            唐奇安v4<em v-if="donchianv4 && donchianv4.open.length" class="navbadge">{{ donchianv4.open.length }}</em><i v-if="!canTab('donchianv4')" class="navlk">🔒</i>
          </button>
          <button v-if="inGroup('donchianv5', grp[0])" :class="{ active: mainTab === 'donchianv5', lk: !canTab('donchianv5') }" @click="navTo('donchianv5', loadDonchianV5)">
            唐奇安v5<em v-if="donchianv5 && donchianv5.open.length" class="navbadge">{{ donchianv5.open.length }}</em><i v-if="!canTab('donchianv5')" class="navlk">🔒</i>
          </button>
          <button v-if="inGroup('donchianv6', grp[0])" :class="{ active: mainTab === 'donchianv6', lk: !canTab('donchianv6') }" @click="navTo('donchianv6', loadDonchianV6)">
            唐奇安v6<em v-if="donchianv6 && donchianv6.open.length" class="navbadge">{{ donchianv6.open.length }}</em><i v-if="!canTab('donchianv6')" class="navlk">🔒</i>
          </button>
          <button v-if="inGroup('donchianv7', grp[0])" :class="{ active: mainTab === 'donchianv7', lk: !canTab('donchianv7') }" @click="navTo('donchianv7', loadDonchianV7)">
            唐奇安v7<em v-if="donchianv7 && donchianv7.open.length" class="navbadge">{{ donchianv7.open.length }}</em><i v-if="!canTab('donchianv7')" class="navlk">🔒</i>
          </button>
          <button v-if="inGroup('donchianv8', grp[0])" :class="{ active: mainTab === 'donchianv8', lk: !canTab('donchianv8') }" @click="navTo('donchianv8', loadDonchianV8)">
            唐奇安v8<em v-if="donchianv8 && donchianv8.open.length" class="navbadge">{{ donchianv8.open.length }}</em><i v-if="!canTab('donchianv8')" class="navlk">🔒</i>
          </button>
          <button v-if="inGroup('donchianv9', grp[0])" :class="{ active: mainTab === 'donchianv9', lk: !canTab('donchianv9') }" @click="navTo('donchianv9', loadDonchianV9)">
            唐奇安v9<em v-if="donchianv9 && donchianv9.open.length" class="navbadge">{{ donchianv9.open.length }}</em><i v-if="!canTab('donchianv9')" class="navlk">🔒</i>
          </button>
          <button v-if="inGroup('donchianv10', grp[0])" :class="{ active: mainTab === 'donchianv10', lk: !canTab('donchianv10') }" @click="navTo('donchianv10', loadDonchianV10)">
            唐奇安v10<em v-if="donchianv10 && donchianv10.open.length" class="navbadge">{{ donchianv10.open.length }}</em><i v-if="!canTab('donchianv10')" class="navlk">🔒</i>
          </button>
          <button v-if="inGroup('volbrk', grp[0])" :class="{ active: mainTab === 'volbrk', lk: !canTab('volbrk') }" @click="navTo('volbrk', loadVolBrk)">
            波動突破<em v-if="volbrkHeld" class="navbadge">{{ volbrkHeld }}</em><i v-if="!canTab('volbrk')" class="navlk">🔒</i>
          </button>
          <button v-if="inGroup('orderblockv2', grp[0])" :class="{ active: mainTab === 'orderblockv2', lk: !canTab('orderblockv2') }" @click="navTo('orderblockv2', loadOrderBlockV2)">
            太陽<em v-if="orderblockv2 && orderblockv2.open.length" class="navbadge">{{ orderblockv2.open.length }}</em><i v-if="!canTab('orderblockv2')" class="navlk">🔒</i>
          </button>
          <button v-if="inGroup('srmtf', grp[0])" :class="{ active: mainTab === 'srmtf', lk: !canTab('srmtf') }" @click="navTo('srmtf', loadSRMTF)">反轉訊號<i v-if="!canTab('srmtf')" class="navlk">🔒</i></button>
          <button v-if="inGroup('polyscout', grp[0])" :class="{ active: mainTab === 'polyscout', lk: !canTab('polyscout') }" @click="navTo('polyscout')">聰明錢共識<i v-if="!canTab('polyscout')" class="navlk">🔒</i></button>
          <button v-if="inGroup('newsalpha', grp[0])" :class="{ active: mainTab === 'newsalpha', lk: !canTab('newsalpha') }" @click="navTo('newsalpha')">消息雷達<i v-if="!canTab('newsalpha')" class="navlk">🔒</i></button>
          <button v-if="inGroup('patterns', grp[0])" :class="{ active: mainTab === 'patterns', lk: !canTab('patterns') }" @click="navTo('patterns')">型態掃描<i v-if="!canTab('patterns')" class="navlk">🔒</i></button>
          <button v-if="inGroup('walls', grp[0])" :class="{ active: mainTab === 'walls', lk: !canTab('walls') }" @click="navTo('walls')">掛單牆<i v-if="!canTab('walls')" class="navlk">🔒</i></button>
        </div>
      </div>
      </template>
    </nav>

    <!-- 個人中心(新版,依 account.html mock:個人摘要 + 推廣中心/會員資格/帳戶設定 三子分頁)-->
    <section v-if="mainTab === 'account'" class="account">
      <div class="acc-head"><h1>個人中心</h1><span class="sub">推廣 · 會員資格 · 帳戶設定</span></div>

      <!-- 個人資料摘要 -->
      <div class="psum">
        <div class="bigav">{{ (username || '?').slice(0, 1).toUpperCase() }}</div>
        <div class="psum-id">
          <div class="nm">{{ username }} <span class="acc-badge">{{ role === 'vip' ? 'VIP 會員' : role === 'admin' ? '管理員' : '一般會員' }}</span></div>
          <div class="acc-meta">註冊 {{ fmtRegDate(regTime) || '—' }}<template v-if="refData"> · 推薦碼 {{ refData.code || '—' }} · 推薦 {{ refData.total }} 人</template></div>
        </div>
        <div class="acc-quick">
          <button class="qbtn" @click="openPwModal">🔑 修改密碼</button>
          <button class="qbtn danger" @click="logout">登出</button>
        </div>
      </div>

      <!-- 子分頁 -->
      <div class="subtabs">
        <button class="subtab" :class="{ on: accountTab === 'ref' }" @click="accountTab = 'ref'">推廣中心</button>
        <button class="subtab" :class="{ on: accountTab === 'vip' }" @click="accountTab = 'vip'">會員資格</button>
        <button class="subtab" :class="{ on: accountTab === 'set' }" @click="accountTab = 'set'">帳戶設定</button>
      </div>

      <!-- 推廣中心 -->
      <div v-show="accountTab === 'ref'">
        <div v-if="refRules.text" class="acc-rulerow"><button class="rulebtn" @click="refRulesShow = true">📋 推廣規則與獎勵制度</button></div>
        <template v-if="refData">
          <div class="card">
            <p class="eyebrow">我的推薦碼</p>
            <div class="codebox">
              <div><div class="cb-lb">分享此碼 / 連結給好友註冊</div><div class="cb-code">{{ refData.code || '—' }}</div></div>
              <button class="cb-cp" @click="copyText(refUrl)">複製連結</button>
            </div>
            <div class="acc-refstats">
              <div class="rstat"><div class="k">總推薦人數</div><div class="v">{{ refData.total }}</div></div>
              <div class="rstat"><div class="k">合格人數</div><div class="v ok">{{ refData.qualified }}</div></div>
              <div class="rstat"><div class="k">已申請獎勵</div><div class="v">{{ refData.applied }} 次</div></div>
            </div>
            <div class="rewardbar">
              <div><div class="rb-t">🎁 推薦獎勵</div><div class="rb-d">已累積 <b class="long">{{ refData.qualified }}</b> 位合格好友 · 每 {{ refData.per_tier }} 位換 1 次額度 · 本月 {{ refData.month_used }}/{{ refData.month_cap }}</div></div>
              <div class="rb-btns">
                <button class="acc-apply" :disabled="!refData.can_usdt || refBusy" @click="applyReward('usdt')">申請 {{ refData.usdt_amt }} USDT</button>
                <button class="acc-apply merch" :disabled="!refData.can_merch || refBusy" @click="applyReward('merch')">BITUNIX 周邊<span v-if="refData.merch_total > 0" class="refstock">剩 {{ refData.merch_left }}</span></button>
              </div>
            </div>
            <p v-if="refData.usdt_why" class="refwhy">30 USDT:{{ refData.usdt_why }}</p>
            <p v-if="refData.merch_why" class="refwhy">周邊:{{ refData.merch_why }}</p>
          </div>

          <div v-if="refData.rewards.length" class="card">
            <p class="eyebrow">申請紀錄</p>
            <div class="tblwrap"><table class="acc-tbl">
              <thead><tr><th>獎勵</th><th>次別</th><th class="r">狀態</th></tr></thead>
              <tbody>
                <tr v-for="w in refData.rewards" :key="w.id">
                  <td>{{ w.kind === 'merch' ? '🎁 BITUNIX 周邊' : ('💵 ' + refData.usdt_amt + ' USDT') }}</td>
                  <td class="mut">第 {{ w.tier }} 次 · 合格 {{ w.qualified }} 位</td>
                  <td class="r"><span class="acc-tag" :class="w.status === 'approved' ? 'ok' : 'pend'">{{ w.status === 'approved' ? '✅ 已通過' : '⏳ 審核中' }}</span></td>
                </tr>
              </tbody>
            </table></div>
          </div>

          <div class="card">
            <p class="eyebrow">推廣名單</p>
            <div v-if="!refData.records.length" class="cmp-empty">還沒有人使用你的推薦碼</div>
            <div v-else class="tblwrap"><table class="acc-tbl">
              <thead><tr><th>用戶</th><th>時間</th><th class="r">是否合格</th></tr></thead>
              <tbody>
                <tr v-for="(r, i) in refData.records" :key="i">
                  <td class="mono">{{ r.username }}</td>
                  <td class="mut">{{ fmtClock(r.created) }}</td>
                  <td class="r"><span class="acc-tag" :class="r.ok ? 'ok' : 'pend'">{{ r.ok ? '✅ 合格' : '未達成' }}</span></td>
                </tr>
              </tbody>
            </table></div>
          </div>
        </template>
        <div v-else class="cmp-empty">載入中…</div>
      </div>

      <!-- 會員資格 -->
      <div v-show="accountTab === 'vip'">
        <div class="card">
          <p class="eyebrow">目前資格</p>
          <div class="vipcard">
            <div class="vip-ring" :class="{ plain: !can('vip') }">{{ role === 'vip' ? 'VIP' : role === 'admin' ? 'ADM' : '一般' }}</div>
            <div class="vip-info">
              <div class="vip-t">{{ role === 'vip' ? '您已是 VIP 會員 🎉' : role === 'admin' ? '管理員帳號' : '一般會員' }}</div>
              <div class="vip-d">{{ can('vip') ? '可使用全部 VIP 策略與即時交易提醒 · 有效中' : '升級 VIP 後可解鎖全部 VIP 策略與即時提醒' }}</div>
            </div>
            <template v-if="role === 'member'">
              <span v-if="vipStatus && vipStatus.status === 'pending'" class="acc-apply done">⭐ 審核中…</span>
              <span v-else-if="vipStatus && vipStatus.status === 'approved'" class="acc-apply done">✅ 已通過</span>
              <button v-else class="acc-apply on" @click="vipShow = true">⭐ 申請 VIP{{ vipStatus && vipStatus.status === 'rejected' ? '(可重新申請)' : '' }}</button>
            </template>
            <span v-else-if="role === 'vip'" class="acc-apply done">✅ 您已是VIP會員!</span>
          </div>
        </div>
        <div class="card">
          <p class="eyebrow">VIP 會員續用資格</p>
          <ul class="acc-rules">
            <li>① 維持使用我們推薦碼的 <b>Bitunix 帳戶</b>,且帳戶保持活躍。</li>
            <li>② 每月達成 <b>指定交易量</b> 或維持 <b>300U 以上</b> 入金額度。</li>
            <li>③ 未達成續用資格者,VIP 權限將於次月調整為一般會員。</li>
          </ul>
        </div>
      </div>

      <!-- 帳戶設定 -->
      <div v-show="accountTab === 'set'">
        <div class="card">
          <p class="eyebrow">帳戶設定</p>
          <div class="srow"><div class="si">🔔</div><div class="st">推播通知<small>整點分析、進場訊號即時推播</small></div><div class="ac"><button class="acc-sbtn" :class="{ done: notifState === 'on' }" :disabled="notifState === 'on'" @click="enableNotifications">{{ notifState === 'on' ? '已開啟' : '開啟' }}</button></div></div>
          <div v-if="canInstall" class="srow"><div class="si">📲</div><div class="st">安裝為 App<small>加到主畫面,像 App 一樣開啟</small></div><div class="ac"><button class="acc-sbtn" @click="installApp">安裝</button></div></div>
          <div class="srow"><div class="si">🔑</div><div class="st">修改密碼<small>6–16 碼,含大小寫 + 數字 + 特殊符號</small></div><div class="ac"><button class="acc-sbtn" @click="openPwModal">修改</button></div></div>
          <div class="srow"><div class="si">🚪</div><div class="st">登出<small>目前登入:{{ username }}</small></div><div class="ac"><button class="acc-sbtn danger" @click="logout">登出</button></div></div>
        </div>

        <!-- 推播項目自選:逐策略 / 逐項。清單已依角色過濾,只顯示自己能開的 -->
        <div class="card" v-if="pushTopics.length">
          <p class="eyebrow">推播項目</p>
          <p class="pushnote">勾選想收到的推播,取消勾選就不再通知該類型(需先在上方「推播通知」開啟)。</p>
          <div v-if="pushStratTopics.length" class="pushgrp">
            <div class="pushgrp-t">策略</div>
            <div class="pushtogs">
              <label v-for="t in pushStratTopics" :key="t.key" class="pushtog" :class="{ on: t.on }">
                <input type="checkbox" :checked="t.on" @change="togglePush(t)"><span>{{ t.label }}</span>
              </label>
            </div>
          </div>
          <div v-if="pushMsgTopics.length" class="pushgrp">
            <div class="pushgrp-t">消息</div>
            <div class="pushtogs">
              <label v-for="t in pushMsgTopics" :key="t.key" class="pushtog" :class="{ on: t.on }">
                <input type="checkbox" :checked="t.on" @change="togglePush(t)"><span>{{ t.label }}</span>
              </label>
            </div>
          </div>
        </div>
      </div>
    </section>

    <!-- 綜合排行 Top 10 (public, scores only) -->
    <section v-if="mainTab === 'ranking'">
      <div class="mk-head">
        <h2>綜合評分排行榜<span class="help" tabindex="0">?<span class="help-pop">綜合評分(OI 變化率 + CVD 趨勢 + 結構 + 動能 + 費率…)。公開版只提供<b>數據與分數</b>,<b>不提供進場/止盈止損點位</b>。⚠️ 非投資建議。</span></span></h2>
        <span class="mk-count" v-if="ranking && ranking.updated_at">每小時更新 · {{ new Date(ranking.updated_at).toLocaleTimeString() }}</span>
      </div>
      <div class="rank-grid" v-if="ranking">
        <section class="card">
          <h3 class="psub"><span class="led long"></span>多頭 Top 10</h3>
          <table class="grid">
            <thead><tr><th>#</th><th>幣種</th><th class="r">綜合分</th><th class="r">OI 1h%</th><th class="r">CVD%</th></tr></thead>
            <tbody>
              <tr v-for="(r, i) in ranking.long" :key="r.coin" class="clickable" @click="openDetail(r.coin)">
                <td class="rank">{{ i + 1 }}</td><td class="coin">{{ r.coin }}</td>
                <td class="r score long"><b>{{ r.score }}</b></td>
                <td class="r" :class="r.oi_chg_1h >= 0 ? 'long' : 'short'">{{ r.oi_chg_1h?.toFixed(2) }}</td>
                <td class="r" :class="r.cvd_ratio >= 0 ? 'long' : 'short'">{{ r.cvd_ratio?.toFixed(2) }}</td>
              </tr>
            </tbody>
          </table>
        </section>
        <section class="card">
          <h3 class="psub"><span class="led short"></span>空頭 Top 10</h3>
          <table class="grid">
            <thead><tr><th>#</th><th>幣種</th><th class="r">綜合分</th><th class="r">OI 1h%</th><th class="r">CVD%</th></tr></thead>
            <tbody>
              <tr v-for="(r, i) in ranking.short" :key="r.coin" class="clickable" @click="openDetail(r.coin)">
                <td class="rank">{{ i + 1 }}</td><td class="coin">{{ r.coin }}</td>
                <td class="r score short"><b>{{ r.score }}</b></td>
                <td class="r" :class="r.oi_chg_1h >= 0 ? 'long' : 'short'">{{ r.oi_chg_1h?.toFixed(2) }}</td>
                <td class="r" :class="r.cvd_ratio >= 0 ? 'long' : 'short'">{{ r.cvd_ratio?.toFixed(2) }}</td>
              </tr>
            </tbody>
          </table>
        </section>
      </div>
      <p v-else class="loading">載入排行榜中…</p>
      <p v-if="role === 'public'" class="radar-note" style="margin-top:14px">
        🔒 想看 <b>OI 儀表板、爆發雷達、VIP 量化訊號(含進出場)</b>?請<b @click="loginOpen = true" style="cursor:pointer;text-decoration:underline">登入</b>會員/VIP。申請方式見公告。
      </p>
    </section>

    <!-- 支撐壓力 (VIP) -->
    <section v-else-if="mainTab === 'sr' && canTab('sr')">
      <div class="mk-head">
        <h2>支撐壓力<span class="help" tabindex="0">?<span class="help-pop">追蹤系統常駐的主流永續幣種(1h 週期)。用左右各 3 根的分形法找 swing low/high,價差 0.4% 內併為一群,取被測 ≥3 次的最近關卡。<b>僅提示,不進場、無止盈止損</b>:最新 1h 收盤跌破支撐或突破壓力時推播(TG + 軟體)。⚠️ 僅供參考,非投資建議。</span></span></h2>
        <span class="mk-count" v-if="sr && sr.levels">{{ sr.levels.length }} 檔有關卡 · 每根 1h 收盤更新</span>
      </div>

      <div class="sup-cards" v-if="sr">
        <div v-for="c in sr.levels" :key="c.coin" class="sup-card"
             :class="{ broken: c.status === 'break_down', broke: c.status === 'break_up' }">
          <div class="sup-coin">{{ c.coin }}</div>
          <div class="sup-price">現價 {{ c.price ? fmtPrice(c.price) : '—' }}</div>
          <div class="sup-level">壓力 <b class="short">{{ c.res_ok ? fmtPrice(c.resistance) : '—' }}</b><small v-if="c.res_ok"> ×{{ c.res_touches }}</small></div>
          <div class="sup-level">支撐 <b class="long">{{ c.sup_ok ? fmtPrice(c.support) : '—' }}</b><small v-if="c.sup_ok"> ×{{ c.sup_touches }}</small></div>
          <div class="sup-tag" :class="(srStatusMeta[c.status] || {}).cls">{{ (srStatusMeta[c.status] || {}).txt || '—' }}</div>
        </div>
      </div>
      <p v-else class="loading">載入中…(首個 1h 收盤週期後才會建立支撐壓力)</p>
      <p class="loginhint" style="margin-top:12px">跌破支撐或突破壓力時,會即時推播給 VIP(需在裝置開啟通知)。</p>
    </section>

    <!-- EMA200 穿越(4H · 爆量脈搏面板的幣 · 純提示)-->
    <section v-else-if="mainTab === 'ema200' && canTab('ema200')">
      <div class="mk-head">
        <h2>EMA200 穿越<span class="help" tabindex="0">?<span class="help-pop">掃描<b>爆量脈搏</b>全市場裡<b>成交額前 200 名</b>(跟爆發雷達同一批規模,扣掉穩定幣),看 <b>4H 收盤價</b>與 <b>4H EMA200</b> 的關係。<br><b>上穿</b>:上一根 4H 收在 EMA200 下方,這一根收在上方;<b>下穿</b>反之。<br>每根 4H 收盤後檢查,剛穿越就推播(需在「個人中心 → 帳戶設定」開啟「EMA200 穿越」通知)。<br>頁面只列<b>最近 24 小時(6 根 4H)內</b>穿越的幣,依穿越方向分成<b>上穿 / 下穿</b>兩個標籤,剛穿越的排最前;「距離」是現價離 EMA200 的 %。上市太新、4H K 線不夠算 EMA200 的幣會跳過。每根 4H 收盤後約 1 分鐘內掃完。下方「穿越紀錄」永久保存,可依時間範圍篩選、分頁查看。<br><b>僅提示,不進場、無止盈止損</b>。⚠️ 僅供參考,非投資建議。</span></span></h2>
        <span class="mk-count" v-if="ema200 && ema200.scanned">掃描 {{ ema200.scanned }} 檔 · EMA200 上方 <b class="long">{{ ema200.above }}</b> / 下方 <b class="short">{{ ema200.below }}</b> · 近 24h 穿越 {{ ema200.rows.length }} 檔</span>
      </div>

      <template v-if="ema200">
        <div class="subtabs" v-if="ema200.scanned">
          <button class="subtab" :class="{ on: ema200Dir === 'up' }" @click="ema200Dir = 'up'">📈 上穿 ({{ ema200Count('up') }})</button>
          <button class="subtab" :class="{ on: ema200Dir === 'down' }" @click="ema200Dir = 'down'">📉 下穿 ({{ ema200Count('down') }})</button>
        </div>
        <div class="sup-cards" v-if="ema200Cards.length">
          <div v-for="c in ema200Cards" :key="c.coin" class="sup-card" :class="ema200Tag(c).card" @click="openDetail(c.coin)" style="cursor:pointer">
            <div class="sup-coin">{{ c.coin }}</div>
            <div class="sup-price">現價 {{ c.price ? fmtPrice(c.price) : '—' }}</div>
            <div class="sup-level">EMA200 <b>{{ fmtPrice(c.ema) }}</b></div>
            <div class="sup-level">距離 <b :class="c.dist_pct >= 0 ? 'long' : 'short'">{{ c.dist_pct >= 0 ? '+' : '' }}{{ c.dist_pct.toFixed(2) }}%</b></div>
            <div class="sup-tag" :class="ema200Tag(c).cls">{{ ema200Tag(c).txt }}</div>
          </div>
        </div>
        <p v-else-if="ema200.scanned" class="empty">最近 24 小時內沒有幣{{ ema200Dir === 'up' ? '上穿' : '下穿' }} EMA200。</p>
        <p v-else class="empty">正在掃描(剛啟動約需 1 分鐘)…</p>
      </template>
      <p v-else class="loading">載入中…</p>

      <!-- 穿越紀錄(DB 分頁,跟策略紀錄同樣的時間範圍 + 分頁)-->
      <div class="mk-head" style="margin-top:20px">
        <h2>穿越紀錄</h2>
        <span class="mk-count">共 {{ ema200Hist.total }} 筆(此範圍)</span>
      </div>
      <div class="timefilter"><span class="tf-label">時間範圍</span><button v-for="p in timePresets" :key="p.ms" :class="{ on: timeWin === p.ms }" @click="timeWin = p.ms">{{ p.label }}</button></div>
      <table class="grid" v-if="ema200Hist.rows.length">
        <thead><tr><th>4H 收盤</th><th>幣種</th><th>方向</th><th class="r">收盤價</th><th class="r">EMA200</th></tr></thead>
        <tbody>
          <tr v-for="(e, i) in ema200Hist.rows" :key="i" class="clickable" @click="openDetail(e.coin)">
            <td class="tsmall">{{ fmtClock(e.bar_time) }}</td>
            <td class="coin">{{ e.coin }}</td>
            <td><span class="otag" :class="e.dir === 'up' ? 'tp' : 'sl'">{{ e.dir === 'up' ? '📈 上穿' : '📉 下穿' }}</span></td>
            <td class="r">{{ fmtPrice(e.close) }}</td>
            <td class="r">{{ fmtPrice(e.ema) }}</td>
          </tr>
        </tbody>
      </table>
      <PageNav :page="ema200Hist.page" :pages="ema200Hist.pages" :total="ema200Hist.total" @go="(p) => (ema200Page = p)" />
      <p v-if="!ema200Hist.total" class="empty">此範圍內尚無穿越紀錄 —— 需等 4H 收盤出現上穿或下穿。</p>
      <p class="loginhint" style="margin-top:12px">剛上穿或下穿時,會推播給 VIP(需在帳戶設定開啟「EMA200 穿越」,並在裝置允許通知)。</p>
    </section>

    <!-- 錘頭/射擊星 型態訊號(1H + 4H · 純提示,不下單)-->
    <PolyscoutBoard v-else-if="mainTab === 'polyscout' && canTab('polyscout')" @toast="(m) => showToast(m)" />
    <!-- 消息雷達(資訊落差):事件流 + 價格反應統計 + 觀察模擬單 -->
    <!-- 型態掃描(1H,成交額前 200)-->
    <PatternBoard v-else-if="mainTab === 'patterns' && canTab('patterns')" />
    <WallBoard v-else-if="mainTab === 'walls' && canTab('walls')" @coin="openDetail" />
    <NewsAlphaBoard
      v-else-if="mainTab === 'newsalpha' && canTab('newsalpha')"
      :can-exit="can('admin')"
      :risky="stratRisky('newsalpha')"
      :tags="stratTagsOf('newsalpha')"
      @coin="openDetail"
      @exit="(id, reload) => manualExitStrat('newsalpha', id, reload)"
      @delete="deleteNewsEvent"
      @clear-all="clearNewsEvents"
      @clear-book="(closedOnly, reload) => clearStrat('newsalpha', reload, closedOnly)"
    />

    <section v-else-if="mainTab === 'srmtf' && canTab('srmtf')">
      <div class="mk-head">
        <h2>反轉訊號<span class="help" tabindex="0">?<span class="help-pop"><b>單根 K 棒反轉型態(錘頭/射擊星)</b>,同時掃 <b>1H 與 4H</b> 收盤。<br><b>錘頭線(做多)</b>:實體很小、下影線明顯較長(遠大於實體)且絕對主導上影線(即使帶一點點上影線仍算)、且當根 low < 前 10 根最低(局部低點)。<br><b>射擊星(做空)</b>:實體很小、上影線明顯較長且絕對主導下影線、且當根 high > 前 10 根最高(局部高點)。<br>顏色不要求。<b>僅提示,不進場、無止盈止損、無下單訊號</b>,命中即推播(TG + 軟體)。⚠️ 僅供參考,非投資建議。</span></span></h2>
        <span class="mk-count" v-if="srmtf && srmtf.hits">最近 {{ srmtf.hits.length }} 筆 · 1H/4H 收盤掃描</span>
      </div>

      <table class="grid" v-if="srmtf && srmtf.hits.length">
        <thead><tr><th>時間</th><th>幣種</th><th>週期</th><th>型態</th><th class="r">收盤價</th></tr></thead>
        <tbody>
          <tr v-for="(h, i) in srmtf.hits" :key="i">
            <td class="tsmall">{{ fmtClock(h.time) }}</td>
            <td class="coin">{{ h.coin }}</td>
            <td><span class="srmtf-badge" :class="{ h4: h.tf === '4H' }">{{ h.tf }}</span></td>
            <td><span class="otag" :class="h.kind === 'hammer' ? 'tp' : 'sl'">{{ h.kind === 'hammer' ? '🔨 錘頭 做多' : '☄️ 射擊星 做空' }}</span></td>
            <td class="r">{{ fmtPrice(h.price) }}</td>
          </tr>
        </tbody>
      </table>
      <p v-else-if="srmtf" class="empty">尚無插針訊號 —— 需等 1H/4H 收盤出現符合條件的錘頭線或射擊星。</p>
      <p v-else class="loading">載入中…</p>
      <p class="loginhint" style="margin-top:12px">1H 或 4H 收盤出現錘頭線/射擊星時,會即時推播(需在裝置開啟通知)。純提示,不含任何下單訊號。</p>
    </section>

    <!-- 爆量脈搏面板 (全市場相對爆量斥候) · admin only -->
    <section v-else-if="mainTab === 'surge' && canTab('surge')">
      <div class="mk-head">
        <h2>爆量脈搏<span class="help" tabindex="0">?<span class="help-pop"><b>全市場 ~700 檔的「相對爆量」斥候</b>(方向①+②的第一段)。<br>不看成交量絕對排名,而看「<b>近窗成交量脈搏 ÷ 該幣自身基線</b>」——問的不是「量大不大」,而是「<b>是不是突然醒了</b>」。<br>資料來自本來就會抓的 all-tickers(零額外 REST),每 2 分鐘更新。<br><b>爆量倍數</b>≥3× 者進「脈衝星」熱名單。<b>盲區</b>=排在 top-80 之外(現有雷達看不到)。<br><b>筆數倍數</b>是抗洗量的輔助訊號(單一鯨魚拉金額但拉不動筆數)。<br>⚠️ 這只是感測器,負責提名可疑對象,不含 OI/CVD 定罪閘門。</span></span></h2>
        <span class="mk-actions"><span class="mk-count" v-if="surge">{{ surge.length }} 檔醒訊 · 每2分更新</span><button class="clearbtn" @click="loadSurge()">刷新</button></span>
      </div>
      <table class="grid" v-if="surge && surge.length">
        <thead><tr>
          <th>幣種</th>
          <th class="r">現價</th>
          <th class="r srt" :class="{ on: surgeSort==='chg24' }" @click="surgeSort='chg24'">24h%</th>
          <th class="r srt" :class="{ on: surgeSort==='surge_x' }" @click="surgeSort='surge_x'">爆量倍數</th>
          <th class="r srt" :class="{ on: surgeSort==='pulse_30m' }" @click="surgeSort='pulse_30m'">近30m脈搏</th>
          <th class="r srt" :class="{ on: surgeSort==='vol_24h' }" @click="surgeSort='vol_24h'">24h量</th>
          <th class="r srt" :class="{ on: surgeSort==='cnt_x' }" @click="surgeSort='cnt_x'">筆數倍數</th>
          <th class="r">量排名</th>
        </tr></thead>
        <tbody>
          <tr v-for="r in surgeRows" :key="r.coin" class="clickable" @click="openDetail(r.coin)">
            <td class="coin">{{ r.coin }}<span v-if="r.hot" class="hotbadge" title="已達脈衝星熱名單門檻(≥3×)">🔥</span></td>
            <td class="r">{{ fmtPrice(r.price) }}</td>
            <td class="r" :class="r.chg24 >= 0 ? 'long' : 'short'">{{ fmtPct(r.chg24) }}</td>
            <td class="r"><b :class="r.surge_x >= 3 ? 'long' : ''">{{ r.surge_x }}×</b></td>
            <td class="r tsmall">{{ (r.pulse_30m/1e6).toFixed(2) }}M</td>
            <td class="r tsmall">{{ (r.vol_24h/1e6).toFixed(1) }}M</td>
            <td class="r tsmall">{{ r.cnt_x }}×</td>
            <td class="r"><span :class="r.top80_out ? 'srge-out' : 'tsmall'">#{{ r.vol_rank }}<template v-if="r.top80_out"> · 盲區</template></span></td>
          </tr>
        </tbody>
      </table>
      <p v-else-if="surge" class="empty">目前無明顯爆量 —— 需等某檔幣的成交量脈搏相對自身基線放大(啟動後需累積約 2 小時基線才開始評分)。</p>
      <p v-else class="loading">載入中…</p>
      <p class="loginhint" style="margin-top:12px">此為觀察面板:純感測器輸出,不含品質閘門、不下單。點列可看該幣詳情。</p>
    </section>

    <!-- VIP 策略免費牆:會員可見「進行中持倉」精簡預覽(幣種/入場價/方向),其餘鎖住 -->
    <section v-else-if="teaserView" class="strat-teaser">
      <div class="mk-head">
        <h2>{{ tabName(mainTab) }}<span class="tier vip stt-tier">VIP</span></h2>
        <span class="mk-count" v-if="stratTeaser">進行中 {{ stratTeaser.count }} 單 · 免費預覽</span>
      </div>
      <div class="stt-banner">
        <span class="stt-lock">🔒</span>
        <div class="stt-btxt">
          <b>此為 VIP 策略</b> —— 免費會員可先看到「進行中的單」有哪些幣、方向與入場價;
          止盈/止損、即時損益、勝率與歷史等完整明細,升級 VIP 後解鎖。
        </div>
        <button class="stt-cta" @click="openReferral()">⭐ 升級 VIP 解鎖完整策略</button>
      </div>
      <table v-if="stratTeaser && stratTeaser.open.length" class="grid stt-table">
        <thead><tr><th>幣種</th><th>方向</th><th class="r">入場價</th><th class="r stt-blur-h">止盈 / 止損</th><th class="r stt-blur-h">即時損益</th></tr></thead>
        <tbody>
          <tr v-for="(t, i) in stratTeaser.open" :key="i">
            <td class="coin">{{ t.coin }}</td>
            <td><span class="dir" :class="t.dir === 'long' ? 'short' : 'long'">{{ t.dir === 'long' ? '做多' : '做空' }}</span></td>
            <td class="r mono">{{ fmtPrice(t.entry) }}</td>
            <td class="r stt-blur">●●●● / ●●●●</td>
            <td class="r stt-blur">＋●●.●%</td>
          </tr>
        </tbody>
      </table>
      <p v-else-if="stratTeaser" class="cmp-empty">目前此策略沒有進行中的單 · 升級 VIP 可看完整歷史與即時訊號</p>
      <p v-else class="loading">載入預覽中…</p>
    </section>

    <!-- 冥王星 (動態ATR 4H 均線收斂) · VIP -->
    <section v-else-if="mainTab === 'conv' && canTab('conv')">
      <div class="mk-head">
        <h2>冥王星<span class="help" tabindex="0">?<span class="help-pop">‼️此訊號為保守策略‼️<br>波動較低，<br>但有機會在行情出來後延續下去。<br><b>分批止盈</b>:TP1/TP2 位在進場→最終止盈的 40%/70%,分三批出場,TP1 後止損移保本、TP2 後移 TP1。<br>下單前務必確認倉位使用總本金「2%」<br>槓桿不超過「25-40x」<br>🌟若遇到盤整行情，可往其他策略觀察更好的交易機會。<br><br>「此為幣種策略分享，不構成任何投資建議。」</span></span></h2>
        <span class="mk-actions"><span class="mk-count" v-if="conv">進行中 {{ conv.open.length }}</span><button v-if="can('admin')" class="clearbtn" @click="clearStrat('conv', loadConv, true)">清已結束</button><button v-if="can('admin')" class="clearbtn" @click="clearStrat('conv', loadConv, false)">全部</button></span>
      </div>
      <div class="shead-row" v-if="stratTagsOf('conv').length"><span class="shead-badge">{{ stratBadge('conv') }}</span><span v-for="tg in stratTagsOf('conv')" :key="tg" class="stag2"># {{ tg }}</span></div>
      <StrategyBook
        :state="conv"
        :book="'conv'"
        :win="0"
        :risky="stratRisky('conv')"
        :tags="stratTagsOf('conv')"
        :stats-order="['type', 'win', 'avg', 'total']"
        :can-exit="can('admin')"
        empty-text="尚無訊號——需等 4H 收盤出現橫盤收斂 + 盈虧比達標(首次啟動需抓取歷史 K 線)。"
        @coin="openDetail"
        @exit="(id) => manualExitStrat('conv', id, loadConv)"
      />
    </section>

    <!-- 微策略共用區(海王星 / 脈衝星家族 / 唐奇安 / 波動突破 / 太陽)· admin only -->
    <section v-else-if="micro && canTab(mainTab)">
      <div class="mk-head">
        <h2>{{ micro.title }}<span class="help" tabindex="0">?<span class="help-pop" v-html="micro.help"></span></span></h2>
        <span class="mk-actions"><span class="mk-count" v-if="microState">進行中 {{ microState.open.length }}</span><button v-if="can('admin') && (mainTab.startsWith('pulsar') || mainTab === 'donchian' || mainTab === 'donchianv2' || mainTab === 'donchianv3' || mainTab === 'donchianv4' || mainTab === 'donchianv5' || mainTab === 'donchianv6' || mainTab === 'donchianv7' || mainTab === 'donchianv8' || mainTab === 'donchianv9' || mainTab === 'donchianv10' || mainTab === 'volbrk')" class="csvbtn" @click="exportCSV">⬇ 匯出 CSV</button><button class="clearbtn" @click="clearStrat(mainTab, micro.load, true)">清已結束</button><button class="clearbtn" @click="clearStrat(mainTab, micro.load, false)">全部</button></span>
      </div>
      <p v-if="dcDiag" class="dcdiag" :class="{ warn: dcDiag.warn }">{{ dcDiag.text }}</p>
      <div class="shead-row" v-if="stratTagsOf(curStrat).length"><span class="shead-badge">{{ stratBadge(mainTab) }}</span><span v-for="tg in stratTagsOf(curStrat)" :key="tg" class="stag2"># {{ tg }}</span></div>

      <StrategyBook
        :state="microState"
        :book="curStrat"
        :win="0"
        :risky="stratRisky(curStrat)"
        :tags="stratTagsOf(curStrat)"
        :stats-order="['total', 'win', 'avg', 'type']"
        :can-exit="can('admin')"
        empty-text="尚無訊號——需等收盤觸發進場訊號(首次啟動需抓取歷史 K 線)。"
        @coin="openDetail"
        @exit="(id) => manualExitStrat(mainTab, id, micro.load)"
      />
    </section>

    <!-- 後台管理 (admin only) -->
    <!-- 推廣管理 (admin) -->
    <section v-else-if="mainTab === 'referral' && can('admin')">
      <!-- 0. 周邊庫存:放最上面,因為庫存歸零會直接關掉所有人的周邊按鈕 -->
      <section class="card adminbox">
        <div class="mk-head"><h3 class="psub">📦 周邊庫存管理</h3></div>
        <div class="merchbox">
          <div class="merchstats">
            <div class="refstat"><div class="refsk">庫存總量</div><div class="refsv">{{ merchStock.total }}</div></div>
            <div class="refstat"><div class="refsk">已申請</div><div class="refsv">{{ merchStock.used }}</div></div>
            <div class="refstat"><div class="refsk">剩餘</div><div class="refsv" :class="merchStock.left > 0 ? 'ok' : 'zero'">{{ merchStock.left }}</div></div>
          </div>
          <div class="merchset">
            <label class="refk">設定總量</label>
            <input class="merchin" type="number" min="0" step="1" v-model.number="merchInput" />
            <button class="okbtn" :disabled="merchBusy" @click="saveMerchStock">儲存</button>
          </div>
        </div>
        <p class="refhint">
          剩餘 = 總量 − 已申請(送出申請就佔用庫存,不等審核通過,否則會超發)。
          剩餘歸零時所有人的「申請周邊」按鈕會自動關閉。總量設成 0 等於停止發放。
        </p>
      </section>

      <!-- 2. 審核獎勵發放(有待審核就置頂,3. 申請時管理員已收到推播) -->
      <section class="card adminbox">
        <div class="mk-head">
          <h3 class="psub">🎁 審核獎勵發放<em v-if="refAdmin && refAdmin.pending" class="navbadge">{{ refAdmin.pending }}</em></h3>
          <span class="mk-count" v-if="refAdmin">共 {{ refAdmin.rewards.length }} 筆申請</span>
        </div>
        <p class="refhint">實際獎勵發放為人工作業,「通過」僅記錄管理員已核可。</p>
        <div v-if="!refAdmin || !refAdmin.rewards.length" class="refempty">目前沒有獎勵申請</div>
        <table v-else class="grid reftbl">
          <!-- 狀態與操作合併:待審核時「按鈕就是狀態」,通過後原地換成已通過+時間 -->
          <thead><tr><th>帳號</th><th>獎勵品項</th><th class="r">申請時合格數</th><th class="r">申請時間</th><th class="r">審核</th></tr></thead>
          <tbody>
            <tr v-for="w in refAdmin.rewards" :key="w.id" :class="{ rowpend: w.status !== 'approved' }">
              <td class="coin"><button class="namebtn" @click="openRefOf(w.username)">{{ w.username }}</button></td>
              <td>
                <span class="tierchip" :class="w.kind === 'merch' ? 'merch' : ''">
                  {{ w.kind === 'merch' ? '🎁 BITUNIX 周邊' : '💵 30 USDT' }}
                </span>
                <small class="tsmall"> 第 {{ w.tier }} 次</small>
              </td>
              <td class="r refnum">{{ w.qualified }}</td>
              <td class="r tsmall">{{ fmtClock(w.applied) }}</td>
              <td class="r">
                <button v-if="w.status !== 'approved'" class="okbtn" @click="approveReward(w.id)">通過</button>
                <span v-else class="doneby">✅ 已通過<small>{{ fmtClock(w.reviewed) }}</small></span>
              </td>
            </tr>
          </tbody>
        </table>
      </section>

      <!-- 1. 每個會員的推廣統計 -->
      <section class="card adminbox">
        <div class="mk-head">
          <h3 class="psub">👥 會員推廣統計</h3>
          <span class="mk-count" v-if="refAdmin">{{ refAdmin.rows.length }} 位</span>
        </div>
        <p class="refhint">
          左半是「他推了誰」的統計,右半是「他自己」被誰推薦、是否完成指定任務。
          <b>待審核的會自動排最上面。</b>點帳號可看該用戶推薦了哪些人。
        </p>
        <table class="grid reftbl">
          <thead><tr>
            <th>帳號</th><th>推薦碼</th><th>角色</th>
            <th class="r">總推薦人數</th><th class="r">合格人數</th><th class="r">申請獎勵次數</th>
            <th>推薦人</th><th class="r">合格審核</th>
          </tr></thead>
          <tbody>
            <tr v-for="r in (refAdmin ? refAdmin.rows : [])" :key="r.username" :class="{ rowpend: r.ref_by && !r.ok }">
              <td class="coin"><button class="namebtn" @click="openRefOf(r.username)">{{ r.username }}</button></td>
              <td class="refcodecell">{{ r.code || '—' }}</td>
              <td><span class="rolechip" :class="r.role">{{ r.role }}</span></td>
              <td class="r refnum" :class="{ zero: !r.total }">{{ r.total }}</td>
              <td class="r refnum" :class="r.qualified ? 'long' : 'zero'">{{ r.qualified }}</td>
              <td class="r refnum" :class="{ zero: !r.applied }">{{ r.applied }}</td>
              <!-- 推薦人:切合格前必須看得到這一票加給誰 -->
              <td class="tsmall">
                <button v-if="r.ref_by" class="namebtn" @click="openRefOf(r.ref_by)">{{ r.ref_by }}</button>
                <span v-else class="refnone">自然註冊</span>
              </td>
              <!-- 合格審核:只有「被推薦的人」才有意義 -->
              <td class="r">
                <div v-if="r.ref_by" class="okcell">
                  <label class="switch" :title="r.ok ? '點擊改為未達成' : '點擊標記合格'">
                    <input type="checkbox" :checked="r.ok" @change="setRefOK(r.username, !r.ok)" />
                    <span class="sw-track"></span>
                  </label>
                  <span class="reflabel" :class="r.ok ? 'refok' : 'refpend'">{{ r.ok ? '合格' : '未達成' }}</span>
                </div>
                <span v-else class="refnone">—</span>
              </td>
            </tr>
          </tbody>
        </table>
      </section>
    </section>

    <section v-else-if="mainTab === 'admin' && can('admin')">
      <div class="mk-head"><h2>後台</h2><span class="mk-count">{{ users.length }} 位使用者</span></div>
      <p v-if="adminMsg" class="admin-msg">{{ adminMsg }}</p>

      <!-- 後台各功能管理標籤 -->
      <nav class="adminnav">
        <button v-for="t in ADMIN_TABS" :key="t[0]" :class="{ on: adminTab === t[0] }" @click="adminTab = t[0]">{{ t[1] }}</button>
      </nav>

      <UserManagement v-if="adminTab === 'users'" :users="users" :current-user="username"
        @reload="loadUsers" @msg="(m) => (adminMsg = m)" @proof="(p) => (proofView = p)" @refof="openRefOf" />

      <!-- 標籤權限 / 策略設定:各自獨立元件,自己載資料 -->
      <TabPermissions v-else-if="adminTab === 'perms'" @changed="loadTabPerms" @msg="(m) => (adminMsg = m)" />
      <StrategySettings v-else-if="adminTab === 'strat'" @changed="loadStratMeta" @msg="(m) => (adminMsg = m)" />
      <SiteSettings v-else-if="adminTab === 'site'" :config="config" :social-links="socialLinks"
        @saved="loadConfig" @msg="(m) => (adminMsg = m)" @toast="(t, k) => showToast(t, k)" />

      <LoginNotice v-else-if="adminTab === 'notice'" :notice="notice"
        @saved="loadNotice" @msg="(m) => (adminMsg = m)" @toast="(t, k) => showToast(t, k)" />
      <!-- 存檔後重新載入會員視角那份,後台改完立刻反映到「我的推廣」的入口 -->
      <ReferralRules v-else-if="adminTab === 'refrules'"
        @msg="(m) => { adminMsg = m; loadRefRules() }" @toast="(t, k) => showToast(t, k)" />
      <PushBroadcast v-else-if="adminTab === 'push'" :articles="articles"
        @toast="(t, k) => showToast(t, k)" />

    </section>

    <!-- 合約市場 (幣種一覽) -->
    <section v-else-if="mainTab === 'list' && home">
      <div class="mk-head">
        <h2>合約市場</h2>
        <span class="mk-count">共 {{ home.total }} 個合約，顯示前 {{ home.market.length }}</span>
      </div>
      <div class="sorttabs">
        <button :class="{ active: marketSort === 'vol' }" @click="marketSort = 'vol'">依成交量</button>
        <button :class="{ active: marketSort === 'gainers' }" @click="marketSort = 'gainers'">漲幅榜</button>
        <button :class="{ active: marketSort === 'losers' }" @click="marketSort = 'losers'">跌幅榜</button>
      </div>
      <table class="grid market">
        <thead>
          <tr><th class="rank">#</th><th>幣種</th><th class="r">價格</th><th class="r">漲跌幅</th><th class="r">24H 成交量</th></tr>
        </thead>
        <tbody>
          <tr v-for="(m, i) in market" :key="m.coin" class="clickable" @click="openDetail(m.coin)">
            <td class="rank">{{ i + 1 }}</td>
            <td class="coin">{{ m.coin }}</td>
            <td class="r">{{ fmtPrice(m.price) }}</td>
            <td class="r"><span class="chip" :class="m.chg >= 0 ? 'long' : 'short'">{{ fmtPct(m.chg) }}</span></td>
            <td class="r vol">{{ fmtNum(m.vol) }}</td>
          </tr>
        </tbody>
      </table>
    </section>

    <!-- 市場熱力圖(獨立分頁):色塊依 24h 漲跌上色、依成交量大小分級,點開幣種明細 -->
    <section v-else-if="mainTab === 'heatmap' && home">
      <div class="mk-head">
        <h2>市場熱力圖<span class="help" tabindex="0">?<span class="help-pop">全市場合約的 24h 漲跌全景。<b>磚塊大小</b>=成交量排名(越大越前),<b>顏色</b>=漲跌幅(綠漲紅跌、越深越極端)。點任一磚看該幣明細。⚠️ 僅供參考,非投資建議。</span></span></h2>
        <span class="mk-count">依成交量前 {{ heatTiles.length }} 檔 · 面積依成交量 · 綠漲紅跌</span>
      </div>
      <!-- 熱力圖:比例式 treemap(面積=成交量),玻璃質感 + 進場/hover/極端脈動動畫 -->
      <div class="mkt-tree">
        <button v-for="(m, i) in heatTree" :key="m.coin" class="heat-tile" :class="[heatSize(m.r), { hot: heatHot(m.chg), up: m.chg >= 0 }]"
          :style="tileStyle(m, i)" :title="m.coin + ' ' + fmtPct(m.chg)" @click="openDetail(m.coin)">
          <span class="ht-coin">{{ m.coin }}</span>
          <span class="ht-chg"><em v-if="heatHot(m.chg)" class="ht-arw">{{ m.chg >= 0 ? '▲' : '▼' }}</em>{{ fmtPct(m.chg) }}</span>
        </button>
      </div>
    </section>

    <!-- OI 儀表板 (score board) -->
    <section v-else-if="mainTab === 'oi'">
      <div class="mk-head">
        <h2>OI 儀表板</h2>
        <span class="mk-count" v-if="boardUpdated">更新：{{ new Date(boardUpdated).toLocaleTimeString() }}</span>
      </div>
      <table class="grid oi-sortable">
        <thead>
          <tr>
            <th class="sortable" @click="sortBoard('coin')">幣種{{ boardArrow('coin') }}</th>
            <th class="r sortable" @click="sortBoard('absScore')" title="點:按評分絕對值(最強訊號)排序">評分{{ boardArrow('absScore') }}</th>
            <th class="sortable" @click="sortBoard('bias')">方向{{ boardArrow('bias') }}</th>
            <th class="sortable" @click="sortBoard('quality')">品質{{ boardArrow('quality') }}</th>
            <th class="r sortable" @click="sortBoard('okx_chg')" title="最新 1 小時 K 棒的漲跌%">1H%{{ boardArrow('okx_chg') }}</th>
            <th class="r sortable" @click="sortBoard('oi_chg_1h')" title="未平倉量近 1 小時變化%">OI 1h%{{ boardArrow('oi_chg_1h') }}</th>
            <th class="r sortable" @click="sortBoard('cvd_ratio')" title="近 12 小時買賣單量差（CVD），正=買方主導">CVD%{{ boardArrow('cvd_ratio') }}</th>
          </tr>
        </thead>
        <tbody>
          <tr v-for="r in boardRows" :key="r.coin" class="clickable" :class="{ selected: r.coin === detailCoin }" @click="openDetail(r.coin)">
            <td class="coin">{{ r.coin }}</td>
            <td :class="['r', 'score', biasClass(r.bias)]">{{ r.score }}</td>
            <td><span class="dir" :class="biasClass(r.bias)">{{ r.bias === 'long' ? '做多' : r.bias === 'short' ? '做空' : '觀察' }}</span></td>
            <td>{{ r.quality }}</td>
            <td class="r" :class="r.okx_chg >= 0 ? 'long' : 'short'">{{ r.okx_chg?.toFixed(2) }}</td>
            <td class="r" :class="r.oi_chg_1h >= 0 ? 'long' : 'short'">{{ r.oi_chg_1h?.toFixed(2) }}</td>
            <td class="r" :class="r.cvd_ratio >= 0 ? 'long' : 'short'">{{ r.cvd_ratio?.toFixed(2) }}</td>
          </tr>
        </tbody>
      </table>
    </section>

    <!-- 多空推薦 = 數據訊號(上)+ 訊號紀錄(下)合併 -->
    <section v-else-if="mainTab === 'signals'">
      <div class="mk-head">
        <h2>多空推薦</h2>
        <span class="mk-count">{{ signals.length }} 個可進場訊號（評分 ≥ 20 / ≤ −20）<template v-if="regimeFilter"> · 順 BTC 趨勢</template><template v-if="qualityFilter"> · OI 收縮</template></span>
      </div>
      <table v-if="signals.length" class="grid signals-grid">
        <thead>
          <tr><th>幣種</th><th>方向</th><th class="r">評分</th><th>推薦指數</th><th>品質</th><th class="r">OI 1h%</th><th class="r">CVD%</th></tr>
        </thead>
        <tbody>
          <tr v-for="r in signals" :key="r.coin" class="clickable" :class="{ selected: r.coin === detailCoin }" @click="openDetail(r.coin)">
            <td class="coin">{{ r.coin }}
              <em v-if="isHighQuality(r)" class="qtag hq" title="OI 收縮 + 費率極端(樣本外最佳組)">★優質</em>
              <em v-else-if="oiContracting(r)" class="qtag good" title="OI 收縮(衰竭/平倉,訊號較可靠)">OI↓</em>
              <em v-else class="qtag warn" title="OI 擴張(新倉湧入,追高風險)">OI↑</em>
            </td>
            <td><span class="dir" :class="biasClass(r.bias)">{{ r.bias === 'long' ? '做多' : '做空' }}</span></td>
            <td :class="['r', 'score', biasClass(r.bias)]">{{ r.score }}</td>
            <td>
              <span class="bars">
                <i v-for="n in 5" :key="n" class="bar" :class="{ on: n <= strengthOf(r.score), [biasClass(r.bias)]: n <= strengthOf(r.score) }"></i>
              </span>
            </td>
            <td>{{ r.quality }}</td>
            <td class="r" :class="r.oi_chg_1h >= 0 ? 'long' : 'short'">{{ r.oi_chg_1h?.toFixed(2) }}</td>
            <td class="r" :class="r.cvd_ratio >= 0 ? 'long' : 'short'">{{ r.cvd_ratio?.toFixed(2) }}</td>
          </tr>
        </tbody>
      </table>
      <p v-else class="empty">目前無確定可進場的訊號（沒有任何幣種評分達到 ±20）</p>

      <!-- 訊號紀錄(併入本頁下方)-->
      <div class="mk-head" style="margin-top:20px">
        <h2>訊號紀錄<span class="help" tabindex="0">?<span class="help-pop">每當追蹤幣種的評分從 &lt;20 跨到 ≥20(或 ≤−20)就記錄當下的時間與價格,方便你回去對照那個時間點的線圖。資料持久保存,重啟不流失。</span></span></h2>
        <span class="mk-count">評分跨過 ±20 的時間點 · 共 {{ scoreHist.total }} 筆(此範圍)</span>
      </div>
      <div class="timefilter"><span class="tf-label">時間範圍</span><button v-for="p in timePresets" :key="p.ms" :class="{ on: timeWin === p.ms }" @click="timeWin = p.ms">{{ p.label }}</button></div>
      <table v-if="scoreHist.rows.length" class="grid">
        <thead><tr><th>時間</th><th>幣種</th><th>方向</th><th class="r">評分</th><th class="r">當時價格</th></tr></thead>
        <tbody>
          <tr v-for="(e, i) in scoreHist.rows" :key="i" class="clickable" @click="openDetail(e.coin)">
            <td class="tsmall">{{ fmtClock(e.time) }}</td>
            <td class="coin">{{ e.coin }}</td>
            <td><span class="dir" :class="e.bias === 'long' ? 'long' : 'short'">{{ e.bias === 'long' ? '做多' : '做空' }}</span></td>
            <td class="r" :class="['score', e.bias === 'long' ? 'long' : 'short']">{{ e.score }}</td>
            <td class="r">{{ fmtPrice(e.price) }}</td>
          </tr>
        </tbody>
      </table>
      <PageNav :page="scoreHist.page" :pages="scoreHist.pages" :total="scoreHist.total" @go="(p) => (scorePage = p)" />
      <p v-if="!scoreHist.total" class="empty">此範圍內尚無訊號紀錄（剛啟動需等有幣種評分跨過 ±20）</p>
    </section>

    <!-- 爆發雷達 (breakout radar, small coins included) -->
    <section v-else-if="mainTab === 'radar'">
      <div class="mk-head">
        <h2>爆發雷達<span class="help" tabindex="0">?<span class="help-pop"><b>點火分數(0–100)</b>：回測驗證的暴噴前兆——「<b>OI 堆積</b>(最強)＋<b>成交量突增</b>＋<b>鯨魚單量</b>＋剛開始微動」，並以 24h 漲幅做「早晚」加權——<b>已經噴一大段的會被降權</b>，讓雷達偏向「<b>剛要發動</b>」而非追高。欄位：<b>量×</b>=近 3h 均量 ÷ 近 48h 均量；<b>OI</b>=未平倉近 12h 變化(堆積)；<b>3H</b>=近 3 小時漲跌。<br>⚠️ 發掘用途、高風險、誤報多，非回測驗證的精準進場訊號。</span></span></h2>
        <span class="mk-count" v-if="radar">掃描 {{ radar.scanned }} 個合約（全市場・含小幣）· 早期優先</span>
      </div>
      <div v-if="radar" class="radar-cols">
        <div class="card">
          <div class="rec-head"><span class="led long"></span>潛在爆衝</div>
          <div class="radar-row rhead"><span>幣種</span><span class="r" title="點火分數 0–100：量增+OI急拉+動能加速+CVD 的綜合強度，越高越可能正在爆發">點火</span><span class="r">24H</span><span class="r" title="近 3h 均量 ÷ 近 48h 均量">量×</span><span class="r" title="未平倉量近 12h 變化(堆積)">OI</span><span class="r" title="近 3 小時漲跌">3H</span></div>
          <div v-for="x in radar.pump" :key="x.coin" class="radar-item clickable" @click="openDetail(x.coin)">
            <div class="radar-row">
              <span class="coin">{{ x.coin }}<small class="vtag">${{ fmtNum(x.vol_24h) }}</small></span>
              <span class="r"><b class="ignite long">{{ x.score }}</b></span>
              <span class="r long">{{ fmtPct(x.chg_24h) }}</span>
              <span class="r">{{ x.vol_spike }}×</span>
              <span class="r" :class="x.oi_chg >= 0 ? 'long' : 'short'">{{ x.oi_chg >= 0 ? '+' : '' }}{{ x.oi_chg }}%</span>
              <span class="r long">{{ fmtPct(x.accel) }}</span>
            </div>
            <div class="radar-entry">現價 <b>{{ fmtPrice(x.price) }}</b> · 止盈 <b class="long">{{ fmtPrice(x.tp) }}</b> · 止損 <b class="short">{{ fmtPrice(x.sl) }}</b></div>
          </div>
          <p v-if="!radar.pump.length" class="empty">目前無爆衝候選</p>
        </div>
        <div class="card">
          <div class="rec-head"><span class="led short"></span>潛在暴跌</div>
          <div class="radar-row rhead"><span>幣種</span><span class="r" title="點火分數 0–100：量增+OI急拉+動能加速+CVD 的綜合強度，越高越可能正在爆發">點火</span><span class="r">24H</span><span class="r" title="近 3h 均量 ÷ 近 48h 均量">量×</span><span class="r" title="未平倉量近 12h 變化(堆積)">OI</span><span class="r" title="近 3 小時漲跌">3H</span></div>
          <div v-for="x in radar.dump" :key="x.coin" class="radar-item clickable" @click="openDetail(x.coin)">
            <div class="radar-row">
              <span class="coin">{{ x.coin }}<small class="vtag">${{ fmtNum(x.vol_24h) }}</small></span>
              <span class="r"><b class="ignite short">{{ x.score }}</b></span>
              <span class="r" :class="x.chg_24h >= 0 ? 'long' : 'short'">{{ fmtPct(x.chg_24h) }}</span>
              <span class="r">{{ x.vol_spike }}×</span>
              <span class="r" :class="x.oi_chg >= 0 ? 'long' : 'short'">{{ x.oi_chg >= 0 ? '+' : '' }}{{ x.oi_chg }}%</span>
              <span class="r short">{{ fmtPct(x.accel) }}</span>
            </div>
            <div class="radar-entry">現價 <b>{{ fmtPrice(x.price) }}</b> · 止盈 <b class="long">{{ fmtPrice(x.tp) }}</b> · 止損 <b class="short">{{ fmtPrice(x.sl) }}</b></div>
          </div>
          <p v-if="!radar.dump.length" class="empty">目前無暴跌候選</p>
        </div>
      </div>
      <p v-else class="loading">雷達掃描中…</p>
    </section>

    <!-- 訊號追蹤 (paper-trading from radar signals) -->
    <!-- 訊號紀錄 (when score crossed ±20) -->
    <section v-else-if="(mainTab === 'paper' || mainTab === 'gamble' || mainTab === 'emaonly') && canTab(mainTab)">
      <div class="mk-head">
        <h2>{{ mainTab === 'gamble' ? '超新星' : mainTab === 'emaonly' ? '銀河' : '星軌' }}<span class="help" tabindex="0">?<span class="help-pop"><template v-if="mainTab === 'gamble'">‼️此訊號為動能策略‼️<br>波動較大風險較高<br>止損概率較大，但止盈較遠。<br><b>分批止盈</b>:TP1/TP2 位在進場→最終止盈的 40%/70%。TP1 平 40%→止損移保本、TP2 平 30%→止損移 TP1、TP3(最終)平剩餘。<br>下單前務必確認倉位使用總本金「1%」<br>槓桿不超過「25%」<br>🌟若遇到洗盤行情風險更高，可往其他策略觀察更好的交易機會。<br><br>「此為幣種策略分享，不構成任何投資建議。」</template><template v-else-if="mainTab === 'emaonly'">‼️此訊號為順勢策略‼️<br>波動較低，<br>但有機會在行情出來後延續下去。<br><b>分批止盈</b>:TP1/TP2 位在進場→最終止盈的 40%/70%,分三批出場,TP1 後止損移保本、TP2 後移 TP1。<br>下單前務必確認倉位使用總本金「2%」<br>槓桿不超過「25-40%」<br>🌟若遇到盤整行情，可往其他策略觀察更好的交易機會。<br><br>「此為幣種策略分享，不構成任何投資建議。」</template><template v-else>‼️此訊號為動能策略‼️<br>波動較大風險較高<br>止損概率較大，但止盈較遠。<br>有機會在行情出來時延續下去。<br><b>分批止盈</b>:TP1/TP2 位在進場→最終止盈的 40%/70%,分三批出場,TP1 後止損移保本、TP2 後移 TP1。<br>下單前務必確認倉位使用總本金「1%」<br>槓桿不超過「25-30%」<br>🌟若遇到洗盤行情風險更高，可往其他策略觀察更好的交易機會。<br><br>「此為幣種策略分享，不構成任何投資建議。」</template></span></span></h2>
        <span class="mk-count" v-if="book">每 60 秒監控 · 自動止盈止損</span>
        <button v-if="can('admin')" class="csvbtn" @click="exportCSV">⬇ 匯出 CSV</button>
        <button v-if="can('admin')" class="clearbtn" @click="clearStrat(curPaperBook, loadPaper, true)">清已結束</button>
      </div>
      <div class="shead-row" v-if="stratTagsOf(curPaperBook).length"><span class="shead-badge">{{ stratBadge(mainTab) }}</span><span v-for="tg in stratTagsOf(curPaperBook)" :key="tg" class="stag2"># {{ tg }}</span></div>

      <div v-if="mainTab === 'emaonly' && book && book.market && book.market.length" class="mkt-bias">
        <span class="mkt-label">大盤方向<span class="help" tabindex="0">?<span class="help-pop">大盤(BTC / ETH)目前 <b>1 小時 EMA 趨勢</b>方向。小幣若<b>逆大盤</b>進場(例如大盤看跌卻做多小幣)風險較高、成功率較低。⚠️ 預設僅供參考;若該策略在後台開啟「<b>大盤過濾</b>」,大盤明確(BTC+ETH 同向)時只允許順向進場,中性/分歧則照策略自己。</span></span></span>
        <span v-for="m in book.market" :key="m.coin" class="mkt-chip" :class="m.ok ? m.bias : 'na'">
          <b class="mkt-coin">{{ m.coin }}</b>
          <span class="mkt-dir">{{ !m.ok ? '評估中…' : m.bias === 'long' ? '看漲 ▲' : m.bias === 'short' ? '看跌 ▼' : '中性 —' }}</span>
        </span>
      </div>

      <p v-if="stratRisky(curStrat)" class="riskwarn">⚠️ 目前盤面使用此策略風險較大,請謹慎操作</p>
      <div v-if="bookF" class="pstats">
        <div class="pstat"><div class="stat-k">策略類型</div><div class="stat-v stat-tags">{{ stratTagsOf(curStrat).join('・') || '—' }}</div></div>
        <div class="pstat"><div class="stat-k">勝率</div><div class="stat-v" :class="paperHist.stats.win_rate >= 50 ? 'long' : 'short'">{{ paperHist.stats.win_rate }}%</div></div>
        <div class="pstat"><div class="stat-k">賺賠比<span class="help" tabindex="0">?<span class="help-pop">平均每次<b>賺</b>的 ÷ 平均每次<b>賠</b>的。&gt;1 代表贏的單平均比輸的單大;和勝率一起看更準(低勝率+高賺賠比也能賺)。</span></span></div><div class="stat-v" :class="(paperHist.stats.payoff || 0) >= 1 ? 'long' : 'short'">{{ paperHist.stats.payoff >= 99.99 ? '∞' : (paperHist.stats.payoff || 0).toFixed(2) }}</div></div>
        <div class="pstat"><div class="stat-k">累計損益</div><div class="stat-v" :class="paperHist.stats.total_pnl >= 0 ? 'long' : 'short'">{{ fmtPct(paperHist.stats.total_pnl) }}</div></div>
      </div>
      <div v-if="paperHist.stats.multi_tp && paperHist.stats.closed" class="tpfunnel">
        <div class="tpf-title">止盈達成漏斗 · 共 {{ paperHist.stats.closed }} 筆已結束</div>
        <div class="tpf-row"><span class="tpf-lbl">TP1 達成</span><span class="tpf-bar"><i :style="{ width: pctOf(paperHist.stats.tp1, paperHist.stats.closed) + '%' }"></i></span><span class="tpf-val">{{ paperHist.stats.tp1 }} 筆 · <b>{{ pctOf(paperHist.stats.tp1, paperHist.stats.closed) }}%</b></span></div>
        <div class="tpf-row"><span class="tpf-lbl">TP2 達成</span><span class="tpf-bar"><i :style="{ width: pctOf(paperHist.stats.tp2, paperHist.stats.closed) + '%' }"></i></span><span class="tpf-val">{{ paperHist.stats.tp2 }} 筆 · <b>{{ pctOf(paperHist.stats.tp2, paperHist.stats.closed) }}%</b></span></div>
        <div class="tpf-row"><span class="tpf-lbl">TP3 達成</span><span class="tpf-bar"><i :style="{ width: pctOf(paperHist.stats.tp3, paperHist.stats.closed) + '%' }"></i></span><span class="tpf-val">{{ paperHist.stats.tp3 }} 筆 · <b>{{ pctOf(paperHist.stats.tp3, paperHist.stats.closed) }}%</b></span></div>
      </div>

      <h3 class="psub" v-if="bookF">進行中 ({{ bookF.open.length }})</h3>
      <div class="tblwrap" v-if="bookF && bookF.open.length"><table class="grid">
        <thead><tr><th>幣種</th><th>方向</th><th class="r">進場</th><th class="r">現價</th><th class="r">未實現%</th><th class="r">最大漲幅</th><th v-if="mainTab !== 'emaonly'" title="動能是否還在(雷達分數+CVD);⚠️贏單常因已漲一段而顯示轉弱,僅供參考">動能</th><th class="r" title="當前資金費率">費率</th><th class="r">止損</th><th class="r">TP1</th><th class="r">TP2</th><th class="r">最終</th><th class="r">進場時間</th><th class="r">持倉</th><th v-if="can('admin')" class="r">操作</th></tr></thead>
        <tbody>
          <tr v-for="t in bookF.open" :key="t.coin + t.open_time" class="clickable" @click="openDetail(t.coin)">
            <td class="coin">{{ t.coin }}</td>
            <td><span class="dir" :class="t.dir === 'long' ? 'long' : 'short'">{{ t.dir === 'long' ? '做多' : '做空' }}</span></td>
            <td class="r">{{ fmtPrice(t.entry) }}</td>
            <td class="r">{{ fmtPrice(t.cur) }}</td>
            <td class="r" :class="t.pnl_pct >= 0 ? 'long' : 'short'"><b>{{ fmtPct(t.pnl_pct) }}</b></td>
            <td class="r long"><b v-if="t.max_gain">{{ fmtPct(t.max_gain) }}</b><span v-else class="tsmall">—</span></td>
            <td v-if="mainTab !== 'emaonly'"><span class="momlight" :class="momClass(t.momentum)">{{ momText(t.momentum) }}</span></td>
            <td class="r tsmall">{{ fmtFund(t.cur_funding) }}</td>
            <td class="r short">{{ fmtPrice(t.sl) }}<small v-if="t.legs >= 2" class="vtag"> 鎖利</small><small v-else-if="t.legs >= 1" class="vtag"> 保本</small></td>
            <td class="r tp-cell" :class="{ hit: t.legs >= 1 }"><template v-if="t.tp1">{{ fmtPrice(t.tp1) }}<small class="tppct">{{ lvlPct(t, t.tp1) }}</small></template><template v-else>—</template></td>
            <td class="r tp-cell" :class="{ hit: t.legs >= 2 }"><template v-if="t.tp2">{{ fmtPrice(t.tp2) }}<small class="tppct">{{ lvlPct(t, t.tp2) }}</small></template><template v-else>—</template></td>
            <td class="r tp-cell" :class="{ hit: t.legs >= 3 }"><template v-if="t.tp">{{ fmtPrice(t.tp) }}<small class="tppct">{{ lvlPct(t, t.tp) }}</small></template><template v-else>—</template></td>
            <td class="r tsmall">{{ fmtClock(t.open_time) }}</td>
            <td class="r">{{ fmtDur(holdMs(t)) }}</td>
            <td v-if="can('admin')" class="r"><button class="exitbtn" @click.stop="mainTab === 'emaonly' ? manualExit(t) : manualExitStrat(curPaperBook, t.id, loadPaper)">手動出場</button></td>
          </tr>
        </tbody>
      </table></div>
      <p v-else-if="bookF" class="empty">目前無進行中的模擬部位</p>

      <h3 class="psub" v-if="paperHist.total">近三個月已結束 <small class="tsmall">{{ histSince() }} 起</small> ({{ paperHist.total }})</h3>
      <div class="tblwrap" v-if="paperHist.rows.length"><table class="grid">
        <thead><tr><th>幣種</th><th>方向</th><th class="r">進場</th><th class="r">出場</th><th>結果</th><th class="r">損益%</th><th class="r">最大漲幅</th><th class="r" title="進場時資金費率">費率</th><th class="r">進場時間</th><th class="r">出場時間</th><th class="r">持倉</th></tr></thead>
        <tbody>
          <tr v-for="(t, i) in paperHist.rows" :key="t.coin + i" class="clickable" @click="openDetail(t.coin)">
            <td class="coin">{{ t.coin }}</td>
            <td><span class="dir" :class="t.dir === 'long' ? 'long' : 'short'">{{ t.dir === 'long' ? '做多' : '做空' }}</span></td>
            <td class="r">{{ fmtPrice(t.entry) }}</td>
            <td class="r">{{ fmtPrice(t.cur) }}</td>
            <td><span class="otag" :class="outcomeCls(t.outcome, t.pnl_pct)">{{ convOutcome(t.outcome, t.pnl_pct) }}</span></td>
            <td class="r" :class="t.pnl_pct >= 0 ? 'long' : 'short'"><b>{{ fmtPct(t.pnl_pct) }}</b></td>
            <td class="r long"><b v-if="t.max_gain">{{ fmtPct(t.max_gain) }}</b><span v-else class="tsmall">—</span></td>
            <td class="r tsmall">{{ fmtFund(t.funding) }}</td>
            <td class="r tsmall">{{ fmtClock(t.open_time) }}</td>
            <td class="r tsmall">{{ fmtClock(t.close_time) }}</td>
            <td class="r">{{ fmtDur(holdMs(t)) }}</td>
          </tr>
        </tbody>
      </table></div>
      <PageNav :page="paperHist.page" :pages="paperHist.pages" :total="paperHist.total" @go="(p) => (paperPage = p)" />
      <p v-if="bookF && !paperHist.total" class="empty">近三個月尚無已結束的模擬交易</p>
    </section>

    <!-- 財經事件 (high-impact US economic calendar) -->
    <EventsBoard v-else-if="mainTab === 'events'" :event-list="eventList" :risk="risk" />

    <!-- 清算 (liquidation feed, OKX) -->
    <LiquidationBoard v-else-if="mainTab === 'flow'" @coin="openDetail" />

    <!-- 資金流向 (宏觀資金:穩定幣供給 DefiLlama + 現貨 ETF 每日淨流 Farside) -->
    <section v-else-if="mainTab === 'capital'">
      <StablecoinBoard />
      <EtfBoard />
    </section>

    <!-- Upbit 公告 (韓文原文自動翻譯為繁體中文) -->
    <UpbitBoard v-else-if="mainTab === 'upbit'" :upbit-notices="upbitNotices" />

    <!-- 市場快訊 (全球新聞事件) -->
    <NewsBoard v-else-if="mainTab === 'news'" :news="news" />

    <!-- 資金費率 (OKX) -->
    <FundingBoard v-else-if="mainTab === 'funding'" @coin="openDetail" />

    <!-- 代幣解鎖 (DefiLlama) -->
    <UnlockBoard v-else-if="mainTab === 'unlock'" />

    <!-- Robinhood 上架 (currency-pair diff) -->
    <RobinhoodBoard v-else-if="mainTab === 'robinhood'" :robinhood="robinhood" />

    <!-- 名人動向 (Hyperliquid 即時倉位 + 動作事件流) -->
    <WhaleBoard v-else-if="mainTab === 'whales'" :admin="can('admin')" @coin="openDetail" @toast="(m) => showToast(m)" />

    <!-- 板塊強弱/輪動 (hourly) -->
    <SectorBoard v-else-if="mainTab === 'sectors'" ref="sectorBoard" @coin="openDetail" />

    <!-- 文章專欄 (Feature 3) -->
    <section v-else-if="mainTab === 'articles'">
      <!-- 內頁 -->
      <template v-if="articleView">
        <button class="backbtn" @click="articleView = null">← 返回列表</button>
        <article class="artpost">
          <h1 class="arttitle">{{ articleView.title }}</h1>
          <div class="arttags"><span v-for="t in articleView.tags" :key="t" class="arttag">{{ t }}</span></div>
          <div v-for="(b, i) in articleView.blocks" :key="i" class="artblock">
            <p v-if="b.type === 'text'" class="arttext">{{ b.text }}</p>
            <img v-else-if="b.type === 'image' && b.image" :src="b.image" class="artimg" />
          </div>
          <div v-if="can('admin')" class="artadmin">
            <button class="regbtn" @click="editArticle(articleView)">編輯</button>
            <button class="pinbtn" :class="{ on: articleView.pinned }" @click="togglePin(articleView)">{{ articleView.pinned ? '取消置頂' : '置頂' }}</button>
            <button class="nobtn" @click="removeArticle(articleView)">刪除</button>
          </div>
        </article>
      </template>

      <!-- 列表 -->
      <template v-else>
        <div class="mk-head">
          <h2>文章專欄</h2>
          <button v-if="can('admin')" class="loginbtn" @click="newArticle">＋ 新增文章</button>
        </div>
        <div v-if="articles.length" class="artgrid">
          <div v-for="a in articles" :key="a.id" class="artcard" :class="{ pinned: a.pinned }" @click="articleView = a">
            <div class="artcard-cover">
              <img v-if="a.cover" :src="a.cover" /><span v-else>JMCH</span>
              <span v-if="a.pinned" class="pinbadge">📌 置頂</span>
            </div>
            <div class="artcard-body">
              <div class="artcard-title">{{ a.title }}</div>
              <div class="arttags"><span v-for="t in a.tags" :key="t" class="arttag">{{ t }}</span></div>
              <div class="artcard-foot">
                <span class="artcard-date">{{ a.created ? new Date(a.created).toLocaleDateString() : '' }}</span>
                <button v-if="can('admin')" class="pinbtn" :class="{ on: a.pinned }" @click.stop="togglePin(a)">{{ a.pinned ? '取消置頂' : '置頂' }}</button>
              </div>
            </div>
          </div>
        </div>
        <p v-else class="empty">尚無文章。</p>
      </template>
    </section>

    <footer>
      <div v-if="socialLinks.length" class="socialbar">
        <a v-for="(s, i) in socialLinks" :key="i" :href="s.url" target="_blank" rel="noopener"
           class="social" :style="{ background: socialInfo(s.platform).color }" :title="socialInfo(s.platform).name">
          <span v-if="socialSvg(s.platform)" class="social-svg" v-html="socialSvg(s.platform)"></span>
          <template v-else>{{ socialInfo(s.platform).icon }}</template>
        </a>
      </div>
      <p class="foot-note">所有數據來自交易所公開 API，僅供研究。評分權重為自訂,請以自己的回測為準。非投資建議。</p>
    </footer>
  </div>

  <!-- 首頁右下懸浮 QR (Feature 4) -->
  <div v-if="authed && config.qr && !qrHidden" class="qrfloat">
    <button class="qrclose" @click="qrHidden = true">✕</button>
    <a v-if="config.qr_link" :href="config.qr_link" target="_blank" rel="noopener"><img :src="config.qr" alt="QR" /></a>
    <img v-else :src="config.qr" alt="QR" />
    <span class="qrcap">掃碼</span>
  </div>

  <!-- asset-proof lightbox (admin) -->
  <div v-if="proofView" class="overlay proofbox" @click="proofView = ''">
    <button class="proofclose" @click.stop="proofView = ''" aria-label="關閉">✕</button>
    <img :src="proofView" class="prooffull" @click="proofView = ''" alt="資產證明" />
  </div>

  <!-- article editor (admin) -->
  <div v-if="artEdit" class="overlay" @click.self="artEdit = null">
    <div class="arteditor" @click.stop>
      <div class="ae-head">
        <h3>{{ artEdit.id ? '編輯文章' : '新增文章' }}</h3>
        <button class="close" @click="artEdit = null">✕</button>
      </div>
      <label class="ae-label">標題</label>
      <input v-model="artEdit.title" class="authin" placeholder="標題" />
      <label class="ae-label">標籤(逗號分隔)</label>
      <input :value="artEdit.tags.join(', ')" @input="setArtTags($event.target.value)" class="authin" placeholder="標籤1, 標籤2" />
      <label class="ae-label">主圖</label>
      <div class="ae-cover">
        <img v-if="artEdit.cover" :src="artEdit.cover" />
        <label class="authfile"><span>{{ artEdit.cover ? '更換主圖' : '＋ 上傳主圖' }}</span><input type="file" accept="image/*,.heic,.heif" hidden @change="onCoverPick" /></label>
      </div>
      <label class="ae-label">內文區塊(圖文穿插)</label>
      <div v-for="(b, i) in artEdit.blocks" :key="i" class="ae-block">
        <div class="ae-block-tools">
          <span class="ae-btype">{{ b.type === 'text' ? '段落' : '圖片' }}</span>
          <button class="minibtn" @click="moveBlock(i, -1)">↑</button>
          <button class="minibtn" @click="moveBlock(i, 1)">↓</button>
          <button class="minibtn del" @click="removeBlock(i)">✕</button>
        </div>
        <textarea v-if="b.type === 'text'" v-model="b.text" class="ae-textarea" placeholder="輸入段落文字…"></textarea>
        <div v-else class="ae-imgblock">
          <img v-if="b.image" :src="b.image" />
          <label class="authfile"><span>{{ b.image ? '更換圖片' : '＋ 上傳圖片' }}</span><input type="file" accept="image/*,.heic,.heif" hidden @change="onBlockImg($event, i)" /></label>
        </div>
      </div>
      <div class="ae-addrow">
        <button class="regbtn" @click="addBlock('text')">＋ 段落</button>
        <button class="regbtn" @click="addBlock('image')">＋ 圖片</button>
      </div>
      <div class="ae-foot">
        <button class="authbtn" @click="saveArticle">儲存</button>
        <button v-if="artEdit.id" class="nobtn" @click="removeArticle(artEdit)">刪除</button>
      </div>
    </div>
  </div>

  <!-- 幣種明細 modal(置中,依 coin.html mock)-->
  <div v-if="detailCoin" class="overlay overlay-center" @click="closeDetail">
    <div class="coinmodal" @click.stop>
      <button class="cm-x" @click="closeDetail">✕</button>
      <p v-if="detailLoading" class="loading" style="padding:32px 24px">載入 {{ detailCoin }} 詳情…</p>
      <!-- 免費牆:被鎖時顯示解鎖面板(不假造點位,只示意被鎖區塊 + 導向登入/VIP) -->
      <div v-else-if="detailLocked" class="lockwall">
        <div class="lw-top">
          <span class="lw-coin">{{ detailCoin }}</span>
          <span v-if="detail && detail.bias_label" class="lw-dir" :class="biasClass(detail.bias)">{{ detail.bias_label }}</span>
          <span class="lw-tag">🔒 完整分析</span>
        </div>
        <!-- 免費可見(依 mock):多空方向 + 綜合評分 -->
        <div v-if="detail" class="lw-teaser">
          <div class="lw-t"><span class="lw-t-k">多空方向</span><span class="lw-t-v" :class="biasClass(detail.bias)">{{ detail.bias_label }}</span></div>
          <div class="lw-t"><span class="lw-t-k">綜合評分</span><span class="dots lw-dots"><span v-for="(on, i) in ratingDots" :key="i" class="seg" :class="{ on, [biasClass(detail.bias)]: on }"></span></span></div>
        </div>
        <div class="lw-body">
          <div class="lw-fog" aria-hidden="true">
            <div class="lw-line" v-for="n in 6" :key="n"><i></i><i></i><i></i></div>
          </div>
          <div class="lw-panel">
            <div class="lw-lock">🔒</div>
            <div class="lw-title">完整評分理由 · 評分依據拆解 · 相關幣種</div>
            <div class="lw-sub">此幣種的完整分析為 {{ role === 'public' ? '會員 / VIP' : 'VIP' }} 內容</div>
            <button class="lw-cta" @click="unlockDetail">{{ role === 'public' ? '登入解鎖' : '加入 VIP 解鎖' }}</button>
            <div class="lw-note">公開版僅顯示方向與分數,完整依據需登入 · ⚠️ 非投資建議</div>
          </div>
        </div>
      </div>
      <p v-else-if="detailError" class="err" style="padding:24px">{{ detailError }}</p>
      <template v-else-if="detail">
        <!-- header:符號 + 幣種 + 板塊 + 現價 -->
        <div class="cm-head">
          <div class="cm-sym">{{ detail.coin.slice(0, 4) }}</div>
          <div class="cm-title">
            <div class="cm-s">{{ detail.coin }} <span class="badge" :class="biasClass(detail.bias)">{{ detail.bias_label }}</span></div>
            <div class="cm-n">{{ detail.sector }} · 永續合約</div>
          </div>
          <div class="cm-price" v-if="detail.price">
            <div class="p">{{ fmtPrice(detail.price) }}</div>
            <div class="c" :class="detail.stats.chg_24h >= 0 ? 'long' : 'short'">{{ fmtPct(detail.stats.chg_24h) }}</div>
          </div>
        </div>
        <div class="cm-body">
          <!-- K 線圖(15m / 1H / 2H / 4H 可切)-->
          <CandleChart :coin="detail.coin" />

          <!-- 方向 + 強度 -->
          <div class="cm-dir" :class="biasClass(detail.bias)">
            <span class="dl">{{ detail.bias === 'long' ? '做多推薦' : detail.bias === 'short' ? '做空推薦' : '中性 · 觀察' }}</span>
            <span class="cm-bars"><i v-for="n in 5" :key="n" :class="{ on: n <= detailBars, [biasClass(detail.bias)]: n <= detailBars }"></i></span>
          </div>

          <!-- 綜合評分 + 評分依據 -->
          <div class="cm-grid">
            <div class="cm-scorebig"><div class="v">{{ detail.rating }}<small>/10</small></div><div class="k">綜合評分</div></div>
            <div class="cm-comp">
              <div v-for="b in detail.breakdown.slice(0, 5)" :key="b.label" class="cm-crow">
                <span class="cl">{{ b.label }}</span>
                <span class="cm-cscore" :class="b.info ? 'muted' : scoreClass(b.score)">{{ b.info ? '參考' : (b.score >= 0 ? '+' : '') + b.score + ' 分' }}</span>
              </div>
            </div>
          </div>

          <!-- 關鍵數據 -->
          <p class="eyebrow">關鍵數據</p>
          <div class="cm-kv">
            <div class="row"><span>未平倉 OI</span><b>{{ fmtNum(detail.stats.oi_value) }}</b></div>
            <div class="row"><span>資金費率</span><b :class="detail.stats.funding_rate >= 0 ? 'long' : 'short'">{{ (detail.stats.funding_rate * 100).toFixed(4) }}%</b></div>
            <div class="row"><span>24h 成交量</span><b>{{ fmtNum(detail.stats.vol_24h) }}</b></div>
            <div class="row"><span>多空比(帳戶)</span><b>{{ detailLSR }}</b></div>
            <div class="row" v-if="detail.high_24h"><span>24h 高</span><b>{{ fmtPrice(detail.high_24h) }}</b></div>
            <div class="row" v-if="detail.low_24h"><span>24h 低</span><b>{{ fmtPrice(detail.low_24h) }}</b></div>
          </div>

          <!-- 評分理由(保留真資料)-->
          <template v-if="detail.rationale && detail.rationale.length">
            <p class="eyebrow">{{ rationaleTitle() }}</p>
            <div class="cm-rationale">
              <div v-for="r in detail.rationale" :key="r.label" class="cm-rrow">
                <span class="rl-label">{{ r.label }}</span>
                <span class="tag" :class="toneClass(r.tone)">{{ r.tag }}</span>
                <span class="rl-text">{{ r.text }}</span>
              </div>
            </div>
          </template>

          <!-- 進場參考:VIP 看得到導引;非 VIP 鎖定 -->
          <p class="eyebrow">進場參考</p>
          <div v-if="can('vip')" class="cm-entry-open">完整進出場點位請見左側各 <b>VIP 策略</b> 分頁(太陽 / 脈衝星 / 星軌 …),依策略即時計算與追蹤。</div>
          <div v-else class="plock">
            <div class="plock-blur" aria-hidden="true"><span>進場 0.XXXX · 止損 0.XXXX</span><span>TP 0.XXXX / 0.XXXX</span></div>
            <div class="plock-lay"><button class="lw-cta" @click="unlockDetail">🔒 {{ role === 'public' ? '登入' : '加入 VIP' }}解鎖進場點位</button></div>
          </div>

          <!-- 相關幣種 -->
          <template v-if="detail.related && detail.related.length">
            <p class="eyebrow">相關幣種 · {{ detail.sector }}</p>
            <div class="related">
              <button v-for="rc in detail.related" :key="rc.coin" class="rc" @click="openDetail(rc.coin)">
                <div class="rc-coin">{{ rc.coin }}</div>
                <div class="rc-chg" :class="rc.chg >= 0 ? 'long' : 'short'">{{ fmtPct(rc.chg) }}</div>
                <div class="rc-score" :class="scoreClass(rc.score)">{{ rc.score >= 0 ? '+' : '' }}{{ rc.score }}</div>
              </button>
            </div>
          </template>

          <p class="cm-note">公開版僅提供數據與評分,不提供進場 / 止盈止損點位。⚠️ 非投資建議。</p>
        </div>
      </template>
    </div>
  </div>
</template>

<style>
:root { color-scheme: dark; }
html { background: #0a0b0e; } /* base colour lives here so the body watermark can sit above it */
body { margin: 0; background: transparent; color: #e8eaed; font-family: var(--f-body); }
/* optimize 改版:標題與品牌用 Chakra Petch、價格/數據用 IBM Plex Mono */
.brand, .mk-head h2, .mk-head h3, .psub, .gauge-title, .gauge-val, .rec-head, .bttl,
.authbox h3, .welcomebox h3, .nb-title, .wc-title { font-family: var(--f-disp); }
.mono, .rec-price, .coin, .score, .gauge-val, td.r, .om, .ignite { font-family: var(--f-mono); font-variant-numeric: tabular-nums; }

/* 側欄/抽屜品牌頭:logo + 站名(桌機側欄與手機抽屜共用)*/
.nav-brand{ display:flex; align-items:center; gap:9px; padding:2px 8px 13px; margin-bottom:6px;
  border-bottom:1px solid var(--c-line); cursor:pointer; }
.nav-brand-logo{ width:60px; height:60px; object-fit:contain; flex:0 0 auto; }
.nav-brand-name{ font-family:var(--f-disp); font-weight:800; font-size:17px; letter-spacing:.4px;
  color:var(--c-gold); text-shadow:0 0 12px rgba(232,184,75,.45); white-space:nowrap; }
.nav-brand:hover .nav-brand-name{ color:var(--c-gold-b); }
/* 無權限分頁:導覽鈕降透明度 + 小鎖頭(仍可點,點了跳提示)*/
.mainnav .navbtns > button.lk{ color:var(--c-mut2); }
.mainnav .navbtns > button.lk:hover{ color:var(--c-txt); }
.mainnav .navbtns > button .navlk{ font-style:normal; font-size:9px; opacity:.6; margin-left:5px; vertical-align:middle; }

/* ============ optimize Phase 1:左側欄外殼(桌機 ≥769)============ */
@media (min-width: 769px){
  .mainnav{
    position:fixed; left:0; top:0; bottom:0; width:var(--side-w);
    display:flex; flex-direction:column; align-items:stretch; gap:2px;
    overflow-y:auto; overscroll-behavior:contain; margin:0;
    padding:calc(14px + env(safe-area-inset-top)) 10px calc(20px + env(safe-area-inset-bottom));
    background:linear-gradient(180deg,#0c0e14,#0a0b0f);
    border-right:1px solid var(--c-line); z-index:60;
  }
  .mainnav .navrow{ display:flex; flex-direction:column; align-items:stretch; gap:2px; margin:8px 0 0; }
  .mainnav .navgroup{
    font-family:var(--f-disp); font-size:9.5px; letter-spacing:2px; text-transform:uppercase;
    color:var(--c-mut2); padding:8px 8px 4px; text-align:left;
  }
  .mainnav .navbtns{ display:flex; flex-direction:column; align-items:stretch; gap:1px; }
  .mainnav .navbtns > button{
    text-align:left; border-radius:9px; padding:8px 11px; font-size:13px; font-weight:500;
    background:transparent; border:none; color:var(--c-mut); position:relative;
  }
  .mainnav .navbtns > button:hover{ background:#13151d; color:var(--c-txt); }
  .mainnav .navbtns > button.active{ background:var(--c-gold-soft); color:var(--c-gold-b); font-weight:600; }
  .mainnav .navbtns > button.active::before{
    content:""; position:absolute; left:0; top:7px; bottom:7px; width:3px; border-radius:3px;
    background:var(--c-gold); box-shadow:0 0 10px var(--c-gold);
  }
  /* 內容區讓出側欄寬度 */
  .topbar, .wrap, .risk-bar, .ddbanner, .riskbar{ margin-left:var(--side-w); }
  .topbar{ position:sticky; top:0; z-index:20; background:rgba(10,11,15,.92); border-bottom:1px solid var(--c-line); }
  .topbar .brand{ display:none; } /* 品牌已移到側欄頂 */
}

/* ============ optimize Phase 3:手機側欄抽屜 ============ */
.side-burger{ display:none; background:none; border:1px solid var(--c-line2); border-radius:8px;
  color:var(--c-txt); width:34px; height:34px; font-size:15px; cursor:pointer; }
.side-scrim{ display:none; }
@media (max-width:768px){
  .side-burger{ display:grid; place-items:center; }
  .side-scrim{ position:fixed; inset:0; background:rgba(0,0,0,.6); z-index:55; }
  .side-scrim.on{ display:block; }
  .mainnav{
    position:fixed; left:0; top:0; bottom:0; width:var(--drawer-w); max-width:82vw; z-index:60;
    overflow-y:auto; overscroll-behavior:contain; margin:0;
    padding:calc(14px + env(safe-area-inset-top)) 10px calc(20px + env(safe-area-inset-bottom));
    transform:translateX(-100%); transition:transform .25s ease;
    background:linear-gradient(180deg,#0c0e14,#0a0b0f); border-right:1px solid var(--c-line);
    display:flex; flex-direction:column; align-items:stretch; gap:2px;
  }
  .mainnav.side-open{ transform:translateX(0) !important; }
  .mainnav .navrow{ display:flex; flex-direction:column; align-items:stretch; gap:2px; margin:8px 0 0; }
  .mainnav .navgroup{ font-family:var(--f-disp); font-size:9.5px; letter-spacing:2px; text-transform:uppercase;
    color:var(--c-mut2); padding:8px 8px 4px; text-align:left; }
  .mainnav .navbtns{ display:flex; flex-direction:column; align-items:stretch; gap:1px; }
  .mainnav .navbtns > button{ text-align:left; border-radius:9px; padding:9px 11px; font-size:13.5px;
    background:transparent; border:none; color:var(--c-mut); }
  .mainnav .navbtns > button.active{ background:var(--c-gold-soft); color:var(--c-gold-b); font-weight:600; }
  .topbar{ flex-wrap:wrap; }
}

/* logo watermark: fixed, centred, low-opacity — shows through page gaps, never over card content */
body::before {
  content: ""; position: fixed; inset: 0; z-index: -1; pointer-events: none;
  background: url('/logo.png') no-repeat center center;
  background-size: min(58vw, 500px);
  opacity: 0.4;
}
.long { color: #2ec26b; } .short { color: #ff5c5c; } .neutral { color: #b8bcc4; }
.err { color: #ff6b6b; font-size: 12px; }
.r { text-align: right; }

/* top bar */
.topbar { display: flex; align-items: center; gap: 16px; border-bottom: 1px solid #1c1f25; background: #0c0e12; position: sticky; top: 0; z-index: 10;
  padding: calc(10px + env(safe-area-inset-top)) calc(20px + env(safe-area-inset-right)) 10px calc(20px + env(safe-area-inset-left)); }
.tickers { display: flex; gap: 18px; font-size: 13px; }
.tk b { color: #8b909a; font-weight: 600; margin-right: 4px; }
.tk em { font-style: normal; margin-left: 4px; font-size: 12px; }
.search { flex: 1; max-width: 420px; background: #16181d; border: 1px solid #23262d; border-radius: 8px; padding: 7px 12px; color: #5c616b; font-size: 13px; }
.topmeta { margin-left: auto; display: flex; align-items: center; gap: 12px; }
.brand { font-size: 12px; color: #8b909a; }
.regime { font-size: 12px; color: #8b909a; }
.regime b { font-weight: 700; }
.regbtn { background: #16181d; border: 1px solid #23262d; color: #8b909a; padding: 4px 10px; border-radius: 8px; cursor: pointer; font-size: 12px; }
.regbtn.on { background: #2a2410; border-color: #e0b341; color: #f4d774; }
.regbtn.login { background: #1b2942; border-color: #5b8def; color: #cfe0ff; }
/* 推薦系統 */
.namebtn { background: none; border: none; color: #c8cdd6; font-size: 12px; font-weight: 600; cursor: pointer; padding: 0; text-decoration: underline dotted rgba(216,173,72,.6); text-underline-offset: 3px; }
.namebtn:hover { color: #d8ad48; }
.refnote { background: rgba(216,173,72,.1); border: 1px solid #3a3320; border-radius: 8px; padding: 8px 10px; font-size: 12px; color: #d8ad48; display: flex; flex-direction: column; gap: 2px; }
.refnote span { color: #8b909a; font-size: 11px; }
.refbox { box-sizing: border-box; background: #14161c; border: 1px solid #23262f; border-radius: 14px; padding: 16px; width: min(560px, 94vw); max-height: 86vh; overflow-y: auto; overscroll-behavior: contain; -webkit-overflow-scrolling: touch; }
/* 我的推廣 modal:置中、往下推、不要滿版高(尤其手機)—— ✕ 才不會頂到瀏覽器列 */
.refover { justify-content: center; align-items: flex-start; padding-top: 8vh; }
.refover .refbox { max-height: 80vh; }
.refhead { display: flex; align-items: center; justify-content: space-between; margin-bottom: 12px; }
.refhead h3 { margin: 0; font-size: 16px; color: #d8ad48; }
.xbtn { background: none; border: none; color: #8b909a; font-size: 18px; cursor: pointer; line-height: 1; }
.refcode, .refurl { display: flex; align-items: center; gap: 8px; background: #1b1e26; border: 1px solid #2b2f3a; border-radius: 9px; padding: 9px 11px; margin-bottom: 8px; }
.refk { font-size: 11px; color: #8b909a; white-space: nowrap; }
.refcodev { font-size: 18px; letter-spacing: 2px; color: #d8ad48; font-family: ui-monospace, monospace; flex: 1; }
.refurlin { flex: 1; background: #0f1116; border: 1px solid #2b2f3a; border-radius: 6px; color: #b9bdc4; font-size: 11px; padding: 5px 7px; min-width: 0; }
.refcopy { background: #2a2f3a; border: 1px solid #3a3f4a; color: #d8ad48; border-radius: 6px; padding: 4px 10px; font-size: 12px; cursor: pointer; white-space: nowrap; }
.refstats { display: grid; grid-template-columns: repeat(3, 1fr); gap: 8px; margin: 12px 0 10px; }
.refstat { background: #1b1e26; border: 1px solid #2b2f3a; border-radius: 9px; padding: 10px; text-align: center; }
.refsk { font-size: 11px; color: #8b909a; margin-bottom: 4px; }
.refsv { font-size: 20px; font-weight: 700; color: #e8e9ec; }
.refsv.ok { color: #2ec26b; }
.refapply .authbtn { width: 100%; }
.refapply .authbtn:disabled { opacity: .45; cursor: not-allowed; }
/* 兩顆兌換按鈕:窄螢幕自動疊成上下,不會擠成兩個沒人按得到的小方塊 */
.refbtns { display: flex; gap: 8px; flex-wrap: wrap; }
.refbtns .authbtn { flex: 1 1 160px; width: auto; }
.authbtn.merch { background: #2a2410; color: #f4d774; border-color: #4a3f18; }
.authbtn.merch:hover:not(:disabled) { background: #3a3216; }
.refstock { font-size: 11px; opacity: .8; margin-left: 6px; }
.refwhy { font-size: 11px; color: #f4d774; margin: 6px 0 0; }
.refhint { font-size: 11px; color: #8b909a; margin: 6px 0 0; line-height: 1.6; }
.refh4 { font-size: 13px; color: #c8cdd6; margin: 14px 0 6px; }
.reftable { display: flex; flex-direction: column; gap: 4px; }
.refrow { display: grid; grid-template-columns: 1fr auto auto; gap: 10px; align-items: center; background: #1b1e26; border-radius: 7px; padding: 7px 10px; font-size: 12px; color: #e8e9ec; }
.refname { font-family: ui-monospace, monospace; }
.refok { color: #2ec26b; font-weight: 600; }
.refpend { color: #8b909a; }
/* 推廣規則入口:放在「我的推廣」標題下方,要一眼看到所以用金色高亮 */
.rulesbtn {
  display: flex; align-items: center; justify-content: space-between; gap: 8px;
  width: 100%; margin: 0 0 14px; padding: 11px 14px; cursor: pointer;
  background: linear-gradient(90deg, #2a2410, #1e1c14);
  border: 1px solid #4a3f18; border-radius: 10px;
  color: #f4d774; font-size: 13px; font-weight: 600;
}
.rulesbtn:hover { background: linear-gradient(90deg, #3a3216, #2a2618); border-color: #6a5a20; }
.rulesgo { font-size: 12px; opacity: .75; font-weight: 400; }
/* 申請 VIP 按鈕 / 狀態:紫金色系,和推廣規則的金色區隔 */
.vipbtn {
  display: flex; align-items: center; justify-content: space-between; gap: 8px;
  width: 100%; margin: 0 0 14px; padding: 11px 14px; cursor: pointer;
  background: linear-gradient(90deg, #2a1a3a, #1c1428);
  border: 1px solid #4a2f6a; border-radius: 10px; color: #d3b3ff; font-size: 13px; font-weight: 600;
}
.vipbtn:not(:disabled):hover { background: linear-gradient(90deg, #3a2450, #2a1c38); border-color: #6a45a0; }
.vipbtn:disabled { cursor: default; justify-content: center; background: linear-gradient(90deg, #1f3324, #16241a); border-color: #3f6a45; color: #8fe0a0; }
.vipnote { width: 100%; margin: 0 0 14px; padding: 11px 14px; border-radius: 10px; font-size: 13px; font-weight: 600; text-align: center; }
.vipnote.pending { background: #2a2410; color: #f4d774; border: 1px solid #4a3f18; }
.vipnote.ok { background: #103a24; color: #2ec26b; border: 1px solid #1f5a34; }
.vipfile { margin-bottom: 10px; }
/* 疊在我的推廣 modal 之上 —— 同樣是 .overlay,不加這行會被蓋住 */
.rulesover { z-index: 60; justify-content: center; align-items: flex-start; padding-top: 12vh; }
.rulesover .refbox { max-height: 78vh; }
/* 申請 VIP modal:置中、往下推,避免 ✕ 頂到手機瀏覽器列/瀏海按不到 */
.vipover { z-index: 60; justify-content: center; align-items: flex-start; }
.vipbox { box-sizing: border-box; background: #14161c; border: 1px solid #23262f; border-radius: 14px;
  padding: 16px; width: min(380px, 88vw); max-height: 78vh; overflow-y: auto; margin-top: 14vh; }
.rulesbody { padding: 2px 0 8px; }
/* pre-line:段落內的單一換行保留(規則常是條列),段落間距靠 <p> */
.rulespara { margin: 0 0 12px; font-size: 13px; line-height: 1.85; color: #c8ccd4; white-space: pre-line; }
.rulespara:last-child { margin-bottom: 0; }
/* 周邊庫存管理 */
.merchbox { display: flex; gap: 16px; flex-wrap: wrap; align-items: flex-end; }
.merchstats { display: flex; gap: 10px; flex: 1 1 260px; }
.merchset { display: flex; gap: 8px; align-items: center; }
.merchin { width: 90px; padding: 7px 10px; border-radius: 8px; border: 1px solid #2a2f3a; background: #14171d; color: #e8eaee; }
.refsv.zero { color: #ff5c5c; }
.tierchip.merch { background: #2a2410; color: #f4d774; }
/* 推廣管理表:欄寬固定,標題不換行(數字欄本來會被中文標題擠爛) */
.reftbl th { white-space: nowrap; font-size: 12px; }
.reftbl td { vertical-align: middle; }
.reftbl .refcodecell { font-family: ui-monospace, SFMono-Regular, Menlo, monospace; font-size: 12px; letter-spacing: 1px; color: #d8ad48; white-space: nowrap; }
.reftbl .refnum { font-size: 15px; font-weight: 700; }
.reftbl .refnum.zero { color: #5c616b; font-weight: 500; } /* 0 不用搶眼 */
.reftbl tr:hover td { background: #14161b; }
.rolechip { display: inline-block; padding: 1px 7px; border-radius: 5px; font-size: 11px; font-weight: 600; background: #1f2229; color: #b8bcc4; }
.rolechip.admin { background: #2a2410; color: #f4d774; }
.rolechip.vip { background: #0e2a44; color: #6db5ff; }
.reftbl .tierchip { display: inline-block; padding: 1px 7px; border-radius: 5px; font-size: 11px; font-weight: 600; background: rgba(216,173,72,.14); color: #d8ad48; white-space: nowrap; }
@media (max-width: 700px) { .reftbl { font-size: 12px; } .reftbl th, .reftbl td { padding: 7px 5px; } .reftbl .refnum { font-size: 14px; } }
/* 每列各自是獨立 grid,欄寬用 auto 會讓各列對不齊 → 一律寫死 */
.reflabel { font-size: 11px; font-weight: 600; text-align: left; }
/* 同理:我的推廣的推薦紀錄也是每列獨立 grid */
.refrow { grid-template-columns: 1fr 108px 56px !important; }
/* 合格審核欄:開關 + 標籤靠右成組(標籤寬度固定,否則各列開關會左右跳) */
.okcell { display: inline-flex; align-items: center; gap: 7px; }
.okcell .reflabel { width: 38px; text-align: left; }
.refnone { color: #5c616b; font-size: 12px; }
.doneby { display: inline-flex; flex-direction: column; align-items: flex-end; gap: 1px; color: #2ec26b; font-size: 12px; font-weight: 600; }
.doneby small { color: #8b909a; font-weight: 400; font-size: 10.5px; }
.reftbl tr.rowpend td { background: rgba(216,173,72,.05); } /* 待審核的列淡淡標一下 */
.refempty { text-align: center; color: #8b909a; font-size: 12px; padding: 14px; }
@media (max-width: 560px) { .refstats { gap: 6px; } .refsv { font-size: 17px; } .refcodev { font-size: 15px; } }
.userchip { font-size: 12px; color: #c8cdd6; display: inline-flex; align-items: center; gap: 6px; }
.userchip em { font-style: normal; background: #2a2410; color: #f4d774; padding: 1px 6px; border-radius: 6px; font-size: 11px; }
.userchip em.regdate { background: none; color: #8b93a1; padding: 0; font-size: 11px; } /* 註冊時間:次要資訊,不做成徽章 */
.loginbox { background: #16181d; border: 1px solid #2a2d35; border-radius: 14px; padding: 22px; width: 300px; display: flex; flex-direction: column; gap: 10px; }
.loginbox h3 { margin: 0 0 4px; }
.loginbox input { background: #0d0f13; border: 1px solid #2a2d35; border-radius: 8px; padding: 9px 11px; color: #e8eaed; font-size: 14px; }
.loginbtn { background: #1b2942; border: 1px solid #5b8def; color: #cfe0ff; padding: 9px; border-radius: 8px; cursor: pointer; font-weight: 700; }
.loginhint { font-size: 11px; color: #8b909a; margin: 2px 0 0; line-height: 1.5; }
.rank-grid { display: grid; grid-template-columns: 1fr 1fr; gap: 14px; }
@media (max-width: 900px) { .rank-grid { grid-template-columns: 1fr; } }
.adminbox { margin-bottom: 14px; }
.newuser { display: flex; flex-wrap: wrap; gap: 8px; align-items: center; }
.newuser input, .newuser select, .grid select { background: #0d0f13; border: 1px solid #2a2d35; border-radius: 7px; padding: 7px 9px; color: #e8eaed; font-size: 13px; }
.newuser .loginbtn { padding: 7px 16px; }
.admin-msg { background: #11161f; border: 1px solid #2a3340; border-radius: 8px; padding: 8px 12px; font-size: 13px; color: #cfe0ff; margin: 0 0 12px; }
.momlight { font-size: 11.5px; white-space: nowrap; padding: 2px 7px; border-radius: 6px; font-weight: 600; }
.mom-alive { background: rgba(46,160,90,0.16); color: #4cd17e; }
.mom-weak { background: rgba(224,179,65,0.16); color: #f4d774; }
.mom-dead { background: rgba(229,72,77,0.16); color: #ff6b6f; }
.betag { display: inline-block; margin-left: 6px; font-size: 11px; padding: 1px 6px; border-radius: 5px; font-weight: 600; background: rgba(74,163,255,0.16); color: #6db5ff; white-space: nowrap; }
.hedgetag { font-size: 11.5px; white-space: nowrap; padding: 2px 7px; border-radius: 6px; font-weight: 600; background: rgba(74,163,255,0.16); color: #6db5ff; }
.qtag { font-size: 10px; font-style: normal; padding: 1px 5px; border-radius: 6px; margin-left: 5px; vertical-align: middle; }
.qtag.hq { background: #2a2410; color: #f4d774; border: 1px solid #e0b341; }
.qtag.good { background: #11261a; color: #4ec77f; }
.qtag.warn { background: #2a2027; color: #c77b8b; }
.opt-grid { display: grid; grid-template-columns: 1fr 1fr; gap: 14px; }
@media (max-width: 900px) { .opt-grid { grid-template-columns: 1fr; } }
.opt-card { padding: 16px; }
.opt-head { display: flex; justify-content: space-between; align-items: baseline; margin-bottom: 12px; }
.opt-coin { font-size: 20px; font-weight: 700; }
.opt-spot { font-size: 18px; }
.opt-metrics { display: grid; grid-template-columns: repeat(3, 1fr); gap: 10px; margin-bottom: 6px; }
.om { background: #16181d; border: 1px solid #23262d; border-radius: 8px; padding: 8px 10px; }
.om-k { font-size: 11px; color: #8b909a; }
.om-v { font-size: 16px; font-weight: 700; margin-top: 2px; }
.om-sub { font-size: 11px; margin-top: 2px; color: #8b909a; }
.opt-sub-h { font-size: 12px; color: #8b909a; margin: 12px 0 6px; font-weight: 600; }
.term-bar { display: grid; grid-template-columns: 64px 1fr 48px; align-items: center; gap: 8px; margin-bottom: 4px; font-size: 12px; }
.term-lab { color: #8b909a; }
.term-track { background: #16181d; border-radius: 4px; height: 8px; overflow: hidden; }
.term-track i { display: block; height: 100%; background: #5b8def; }
.term-iv { text-align: right; }
.opt-walls { display: grid; grid-template-columns: 1fr 1fr; gap: 14px; margin-top: 4px; }
.wall-row { display: flex; justify-content: space-between; font-size: 12px; padding: 3px 0; border-bottom: 1px solid #1a1c21; }
.wall-row .near { color: #f4d774; font-weight: 700; }
.timefilter { display: flex; align-items: center; gap: 6px; flex-wrap: wrap; margin: 10px 0 14px; }
.timefilter .tf-label { font-size: 12px; color: #8b909a; margin-right: 2px; }
.timefilter button { background: #16181d; border: 1px solid #23262d; color: #c8cdd6; padding: 4px 12px; border-radius: 8px; cursor: pointer; font-size: 12px; }
.timefilter button.on { background: #1b2942; border-color: #5b8def; color: #cfe0ff; }
.timefilter .tf-note { font-size: 11px; color: #6b7078; margin-left: 6px; }
.timefilter .tf-sort { margin-left: auto; border-color: #3a3320; color: #e0b341; }
.timefilter .tf-sort.on { background: #2a2410; border-color: #e0b341; color: #f4d774; }
.ddbanner { display: flex; align-items: center; gap: 12px; flex-wrap: wrap; padding: 8px 16px; font-size: 12px; }
.ddbanner.down.lv-high { background: #3a1014; border-bottom: 1px solid #6b1f27; }
.ddbanner.down.lv-mid { background: #2e2410; border-bottom: 1px solid #5c4a1a; }
.ddbanner.up { background: #0e2417; border-bottom: 1px solid #1f5c3a; }
.ddbanner .dd-lv { font-weight: 800; }
.ddbanner.down.lv-high .dd-lv { color: #ff7a8a; }
.ddbanner.down.lv-mid .dd-lv { color: #f4d774; }
.ddbanner.up .dd-lv { color: #4ec77f; }
.ddbanner .dd-why { color: #c8cdd6; }
.ddbanner .dd-act { color: #cfd3da; margin-left: auto; font-weight: 600; }
.riskbar { display: flex; align-items: center; gap: 14px; flex-wrap: wrap; padding: 7px 16px; font-size: 12px; border-bottom: 1px solid #1a1c21; background: #121317; }
.riskbar.risk-on { background: #0e1a12; }
.riskbar.risk-off { background: #1c1113; }
.rb-light { font-size: 10px; }
.rb-light.risk-on { color: #4ec77f; }
.rb-light.risk-off { color: #e06a82; }
.rb-light.neutral { color: #8b909a; }
.rb-tag { font-weight: 700; }
.rb-items { display: flex; gap: 12px; flex-wrap: wrap; color: #8b909a; }
.rb-it b { font-weight: 700; }
.rb-us { color: #c8cdd6; }
.rb-us.hot { color: #f4d774; }
.rb-reason { color: #c77b8b; }
.rb-events { display: flex; gap: 10px; flex-wrap: wrap; }
.rb-ev { color: #e0b341; }
.rb-ev.released { color: #8b909a; }
.rb-ev b { color: inherit; font-weight: 700; }
.rb-note { margin-left: auto; color: #6b7078; cursor: help; }
.ev-done { opacity: 0.5; }
.ev-soon { background: #221a0e; }
.ev-cd { color: #e0b341; font-weight: 700; }
.liqsum { display: flex; gap: 12px; flex-wrap: wrap; margin: 8px 0 4px; }
.liqbox { background: #16181d; border: 1px solid #23262d; border-radius: 10px; padding: 10px 14px; min-width: 140px; }
.liqbox .stat-v { font-size: 18px; font-weight: 700; margin-top: 2px; }
.chart-card { padding: 12px 14px; }
.chart-head { display: flex; justify-content: space-between; align-items: center; margin-bottom: 8px; }
.iv-toggle button { background: #16181d; border: 1px solid #23262d; color: #c8cdd6; padding: 2px 10px; border-radius: 6px; cursor: pointer; font-size: 12px; margin-left: 4px; }
.iv-toggle button.on { background: #1b2942; border-color: #5b8def; color: #cfe0ff; }
.kchart { width: 100%; height: 180px; display: block; background: #0d0f13; border-radius: 8px; }
.kchart line { stroke-width: 1; }
.k-up { stroke: #4ec77f; }
.k-dn { stroke: #e06a82; }
.k-up-f { fill: #4ec77f; }
.k-dn-f { fill: #e06a82; }
.chart-meta { display: flex; justify-content: space-between; font-size: 11px; color: #8b909a; margin-top: 6px; }
.ema-legend { display: flex; gap: 8px; }
.ema-legend i { font-style: normal; font-weight: 700; }
.loading.sm { font-size: 12px; padding: 8px; }
.opt-card { overflow: visible; }
.info { position: relative; display: inline-block; width: 14px; height: 14px; line-height: 14px; margin-left: 4px; border-radius: 50%; background: #2a2d35; color: #9aa0aa; font-size: 9px; font-weight: 700; font-style: normal; text-align: center; cursor: help; vertical-align: middle; }
.info .bubble { display: none; position: absolute; left: 0; top: 20px; width: 210px; background: #0d0f13; border: 1px solid #2f333c; border-radius: 8px; padding: 8px 10px; font-size: 11px; font-weight: 400; line-height: 1.55; color: #c8cdd6; text-align: left; white-space: normal; z-index: 60; box-shadow: 0 8px 24px rgba(0, 0, 0, 0.55); }
.info .bubble b { color: #e8eaed; }
.info:hover .bubble { display: block; }
.info .bubble.wide { width: 270px; }
.bubble .reason { display: block; margin-top: 4px; }
.bubble .reason.dim { color: #8b909a; margin-top: 6px; }
.opt-bias { font-size: 12px; font-style: normal; font-weight: 700; padding: 2px 8px; border-radius: 7px; margin-left: 8px; vertical-align: middle; }
.opt-bias.long { background: #11261a; color: #4ec77f; }
.opt-bias.short { background: #2a2027; color: #e06a82; }
.opt-bias.neutral { background: #1f2228; color: #c8cdd6; }
.opt-bias .info { background: rgba(255, 255, 255, 0.18); color: inherit; }
/* right-column metrics: open bubble leftward so it doesn't clip off-card */
.opt-metrics .om:nth-child(3n) .info .bubble,
.wall-col:last-child .info .bubble { left: auto; right: 0; }

.wrap { max-width: 1200px; margin: 0 auto; padding: 18px 20px 64px; }

/* three cards */
.cards { display: grid; grid-template-columns: 1fr 1fr 1fr; gap: 14px; margin-bottom: 18px; }
.card { background: #14161b; border: 1px solid #23262d; border-radius: 14px; padding: 16px; }
.rec-head { display: flex; align-items: center; gap: 8px; font-weight: 600; font-size: 14px; margin-bottom: 12px; }
.led { width: 9px; height: 9px; border-radius: 50%; display: inline-block; }
.led.long { background: #2ec26b; } .led.short { background: #ff5c5c; }
.rec-cols, .rec-row { display: grid; grid-template-columns: 1.2fr 1fr 1.1fr 0.8fr; align-items: center; gap: 6px; }
.rec-cols { font-size: 11px; color: #8b909a; padding: 4px 6px; }
.rec-row { width: 100%; background: none; border: none; color: inherit; padding: 9px 6px; border-top: 1px solid #1c1f25; cursor: pointer; font-size: 13px; text-align: left; }
.rec-row:hover { background: #1a1d23; border-radius: 8px; }
.rec-row.featured { background: #12281c; border-radius: 8px; border-top-color: transparent; box-shadow: inset 3px 0 0 #2ec26b; }
.rec-row.featured:hover { background: #163322; }
.rec-row.featured.short-feat { background: #281414; box-shadow: inset 3px 0 0 #ff5c5c; }
.rec-row.featured.short-feat:hover { background: #331818; }
.hot { font-style: normal; font-size: 9px; font-weight: 700; color: #062a17; background: #2ec26b; border-radius: 4px; padding: 1px 5px; margin-left: 2px; }
.hot.short-hot { color: #2a0606; background: #ff5c5c; }
.rec-coin { font-weight: 600; display: flex; align-items: center; gap: 6px; }
.medal { font-style: normal; font-size: 13px; width: 16px; text-align: center; }
.rec-price { font-variant-numeric: tabular-nums; color: #c8ccd4; }
.bars { display: flex; gap: 2px; }
.bar { width: 6px; height: 14px; border-radius: 2px; background: #23262d; }
.bar.on.long { background: #2ec26b; } .bar.on.short { background: #ff5c5c; }
.empty { color: #5c616b; font-size: 12px; text-align: center; padding: 16px 0; }

/* gauge */
.gauge { display: flex; flex-direction: column; align-items: center; }
.gauge-title { font-weight: 600; font-size: 14px; align-self: center; margin-bottom: 4px; }
.gsvg { width: 100%; max-width: 240px; }
.gauge-val { font-size: 34px; font-weight: 800; line-height: 1; margin-top: -4px; }
.gauge-label { font-size: 13px; margin-top: 4px; }
.gauge-prev { font-size: 11px; color: #8b909a; margin-top: 4px; }
.gauge-prev em { font-style: normal; }
.gauge-zones { display: flex; gap: 8px; font-size: 10px; color: #5c616b; margin-top: 10px; }

/* nav */
.mainnav { display: flex; flex-direction: column; gap: 8px; margin: 8px 0 16px; }
.navrow { display: flex; align-items: flex-start; gap: 10px; }
.navrow + .navrow { padding-top: 8px; border-top: 1px solid #1c1f25; }
.navgroup { flex: 0 0 34px; font-size: 11px; font-weight: 700; letter-spacing: .5px; color: #7a8089; padding-top: 8px; }
.navbtns { display: flex; flex-wrap: wrap; gap: 8px; flex: 1 1 auto; min-width: 0; }
.mainnav button { background: #16181d; border: 1px solid #23262d; color: #b8bcc4; padding: 6px 14px; border-radius: 8px; cursor: pointer; font-size: 13px; }
.mainnav button.active { background: #2a2410; border-color: #e0b341; color: #f4d774; }

/* breakout radar */
.radar-note { font-size: 12px; color: #8b909a; margin: 0 0 12px; line-height: 1.6; }
.radar-cols { display: grid; grid-template-columns: 1fr 1fr; gap: 14px; }
.radar-row { display: grid; grid-template-columns: 1.3fr 0.6fr 0.8fr 0.6fr 0.8fr 0.8fr; gap: 6px; align-items: center; padding: 8px 6px 2px; font-size: 12px; font-variant-numeric: tabular-nums; }
.radar-row.rhead { color: #8b909a; font-size: 11px; padding-bottom: 4px; }
.radar-item { border-top: 1px solid #1c1f25; cursor: pointer; }
.radar-item:hover { background: #1a1d23; border-radius: 8px; }
.radar-entry { font-size: 11px; color: #8b909a; padding: 0 6px 8px; }
.radar-entry b { color: #c8ccd4; font-weight: 600; font-variant-numeric: tabular-nums; }
.radar-row .coin { display: flex; flex-direction: column; line-height: 1.2; }
.vtag { font-size: 10px; color: #5c616b; font-weight: 400; }
.ignite { font-size: 14px; font-weight: 800; }
@media (max-width: 760px) { .radar-cols { grid-template-columns: 1fr; } }

/* paper trading */
.pstats { display: grid; grid-template-columns: repeat(4, 1fr); gap: 10px; margin-bottom: 16px; }
.pstat { background: #14161b; border: 1px solid #23262d; border-radius: 12px; padding: 12px 14px; }
.psub { font-size: 14px; margin: 18px 0 8px; }
.dir { font-size: 11px; padding: 2px 8px; border-radius: 6px; }
.dir.long { background: #103a24; color: #2ec26b; } .dir.short { background: #3a1010; color: #ff5c5c; }
.otag { font-size: 11px; padding: 2px 8px; border-radius: 6px; }

/* 支撐壓力卡片 */
.sup-cards { display: grid; grid-template-columns: repeat(4, 1fr); gap: 10px; margin: 6px 0 4px; }
.sup-card { background: #16181d; border: 1px solid #23262d; border-radius: 10px; padding: 12px 14px; }
.sup-card.broken { border-color: #6a2020; background: #1c1416; }
.sup-card.broke { border-color: #1f5a34; background: #101a14; }
.sup-coin { font-size: 15px; font-weight: 700; color: #f4f5f7; }
.sup-price { font-size: 11px; color: #8b909a; margin-top: 2px; }
.sup-level { font-size: 13px; color: #c8ccd4; margin-top: 8px; }
.sup-level b { font-size: 15px; }
.sup-level b.long { color: #2ec26b; } .sup-level b.short { color: #ff5c5c; }
.sup-level small { font-size: 10px; color: #6b7078; }
/* 多週期支壓:每張卡兩排(1H/4H)*/
.srmtf-tf { display: flex; align-items: baseline; gap: 8px; margin-top: 8px; }
.srmtf-badge { flex: none; font-size: 10px; font-weight: 700; padding: 1px 6px; border-radius: 5px; background: #22303f; color: #6db5ff; }
.srmtf-badge.h4 { background: #2f2a14; color: #f4d774; }
.srmtf-lv { font-size: 12px; color: #c8ccd4; }
.srmtf-lv b { font-size: 13px; }
.srmtf-lv b.long { color: #2ec26b; } .srmtf-lv b.short { color: #ff5c5c; }
.srmtf-lv small { font-size: 10px; color: #6b7078; }
.sup-tag { display: inline-block; margin-top: 10px; font-size: 11px; padding: 2px 8px; border-radius: 6px; }
.sup-tag.short { background: #3a1010; color: #ff5c5c; }
.sup-tag.long { background: #103a24; color: #2ec26b; }
.sup-tag.neutral { background: #1f2229; color: #b8bcc4; }
@media (max-width: 640px) { .sup-cards { grid-template-columns: repeat(2, 1fr); } }
.otag.tp { background: #103a24; color: #2ec26b; } .otag.sl { background: #3a1010; color: #ff5c5c; } .otag.expired { background: #1f2229; color: #b8bcc4; } .otag.reversed { background: #2a2410; color: #f4d774; } .otag.trail { background: #11261a; color: #4ec77f; } .otag.hedge { background: #0e2a44; color: #6db5ff; }
.tsmall { font-size: 11px; color: #8b909a; }
.upbit-link { color: #e8eaed; text-decoration: none; font-weight: 600; }
.upbit-link:hover { color: #4aa3ff; text-decoration: underline; }
.upbit-orig { font-size: 11px; color: #6b7078; margin-top: 2px; }
.newscat { display: inline-block; font-size: 11px; padding: 1px 7px; border-radius: 5px; white-space: nowrap; background: #1f2229; color: #b8bcc4; }
.newscat.nc-figure { background: #2a2410; color: #f4d774; }
.newscat.nc-cb { background: #10233a; color: #6db5ff; }
.newscat.nc-trade { background: #2f1e10; color: #f0a24b; }
.newscat.nc-geo { background: #3a1010; color: #ff8a8a; }
.newscat.nc-reg { background: #10202f; color: #7fb0d8; }
.newscat.nc-hack { background: #3a1408; color: #ff9b57; }
.newscat.nc-inst { background: #1a1030; color: #b79cff; }
.newscat.nc-whale { background: #08303a; color: #5fd0e0; }
.newscat.nc-crypto { background: #103a24; color: #4cd17e; }
.newscat.nc-misc { background: #1f2229; color: #b8bcc4; }
.navbadge { font-style: normal; font-size: 10px; font-weight: 700; background: #e0b341; color: #1a1407; border-radius: 8px; padding: 0 6px; margin-left: 6px; }
.dir { display: inline-block; font-size: 12px; font-weight: 700; padding: 2px 8px; border-radius: 6px; }
.dir.long { background: #103a24; color: #2ec26b; } .dir.short { background: #3a1010; color: #ff5c5c; }

/* market head + sort */
.mk-head { display: flex; align-items: baseline; justify-content: space-between; margin-bottom: 10px; }
.mk-head h2 { font-size: 16px; margin: 0; }
.mk-count { font-size: 12px; color: #8b909a; }
.rh-grid { display: grid; grid-template-columns: repeat(auto-fill, minmax(120px, 1fr)); gap: 10px; }
.rh-card { background: #14161c; border: 1px solid #23262d; border-radius: 10px; padding: 10px 12px; }
.rh-card.isnew { border-color: #d8ad48; background: #1a1710; }
.rh-code { font-weight: 700; color: #e8e9ec; font-size: 15px; display: flex; align-items: center; gap: 6px; }
.rh-new, .new-dot { background: #d8ad48; color: #14161c; font-size: 10px; font-weight: 700; padding: 1px 5px; border-radius: 5px; }
.rh-name { font-size: 12px; color: #9aa0a8; margin-top: 3px; overflow: hidden; text-overflow: ellipsis; white-space: nowrap; }
.rh-sym { font-size: 11px; color: #6b7078; margin-top: 2px; }
.sec-summary { background: #14161c; border: 1px solid #23262d; border-radius: 10px; padding: 9px 13px; margin-bottom: 10px; font-size: 13px; color: #c9cdd4; line-height: 1.6; }
.sec-detail td { background: #101218; padding: 8px 12px 10px; }
.sec-detail-lbl { font-size: 11px; color: #8b909a; margin-right: 8px; }
.sec-chip { display: inline-block; font-size: 11.5px; padding: 2px 7px; margin: 2px 4px 2px 0; border-radius: 5px; }
.sec-chip.up { background: #133027; color: #5fd39a; }
.sec-chip.down { background: #2f1a1a; color: #e0857f; }
.dcdiag { margin: 2px 0 8px; font-size: 12px; color: var(--muted, #8b93a7); }
.dcdiag.warn { color: #f0616d; }
.strat-toggles { display: grid; grid-template-columns: repeat(auto-fill, minmax(300px, 1fr)); gap: 8px 14px; margin: 4px 0 6px; }
.stratcfg { border: 1px solid #2b2e36; border-radius: 8px; padding: 9px 10px; display: flex; flex-direction: column; gap: 7px; }
.stratcfg-line { display: flex; align-items: center; flex-wrap: wrap; gap: 6px; }
.stratcfg-k { font-size: 11px; color: #8b909a; min-width: 56px; }
.stratcfg-num { width: 66px; background: #1b1d23; border: 1px solid #363943; border-radius: 6px; color: #e6e8ec; padding: 3px 6px; font-size: 12px; }
.stratcfg-num.sm { width: 52px; }
.stratcfg-mini { display: inline-flex; align-items: center; gap: 3px; font-size: 11px; color: #8b909a; }
.stratcfg .minibtn, .stratcfg .roleopt { white-space: nowrap; } /* 窄螢幕下按鈕文字不要斷行 */
.stratcfg-hint.warn { color: #d8ad48; }
.stratcfg-hint { font-size: 10px; color: #71767f; }
.stratcfg-chk { display: flex; align-items: center; gap: 4px; font-size: 11px; color: #cdd0d6; cursor: pointer; }
.stratcfg-chk.dim { color: #62666e; cursor: not-allowed; }
.stratcfg-chk.dim input { cursor: not-allowed; }
.stratcfg-dep { font-size: 10px; color: #b4642a; margin: -3px 0 0 4px; }
/* 標籤權限 */
.tabperms { display: grid; grid-template-columns: repeat(auto-fill, minmax(260px, 1fr)); gap: 6px 14px; margin: 4px 0 8px; }
/* 後台功能分頁 */
.adminnav { display: flex; flex-wrap: wrap; gap: 6px; margin: 10px 0 12px; }
.adminnav button { background: #1b1e26; border: 1px solid #2b2f3a; color: #b9bdc4; border-radius: 8px; padding: 5px 12px; font-size: 13px; cursor: pointer; }
.adminnav button.on { background: #2f4a7a33; border-color: #4a7ad4; color: #9dc0ff; font-weight: 700; }
.tabperm-row { display: flex; align-items: center; gap: 8px; }
.tabperm-name { flex: 1; font-size: 13px; color: #cdd0d6; display: inline-flex; align-items: center; gap: 4px; }
.tabperm-lock { font-style: normal; font-size: 11px; opacity: .7; }
.tabperm-opts { display: inline-flex; gap: 3px; }
.roleopt { background: #24262c; border: 1px solid #363943; color: #8b909a; border-radius: 6px; padding: 3px 8px; font-size: 11px; cursor: pointer; }
.roleopt.on { background: #2f4a7a33; border-color: #4a7ad4; color: #9dc0ff; font-weight: 700; }
.roleopt.dim { opacity: .45; cursor: not-allowed; }
.tabperm-sep { color: #4a4e57; font-weight: 700; margin: 0 2px; } /* 身分 · 類型 分隔 */
.kindopt.on { background: #2a401f33; border-color: #5a9a3d; color: #a9dd8b; } /* 類型選中:綠系,和身分(藍)區隔 */
.tagchip { background: #24262c; border: 1px solid #363943; color: #8b909a; border-radius: 999px; padding: 2px 9px; font-size: 11px; cursor: pointer; transition: all .12s; }
.tagchip.on { background: #2ea86a22; border-color: #2ea86a; color: #57d495; }
.stat-tags { font-size: 12px !important; color: #cdd0d6 !important; line-height: 1.35; }
.riskwarn { background: #4a2b1a; border: 1px solid #b4642a; color: #ffbf7d; border-radius: 8px; padding: 9px 12px; font-size: 13px; font-weight: 600; margin: 8px 0; line-height: 1.5; }
.strat-row { display: flex; align-items: center; gap: 9px; }
.strat-name { flex: 1; font-size: 13px; color: #cdd0d6; }
.strat-status { font-size: 11px; width: 28px; }
.toggle { width: 40px; height: 22px; border-radius: 11px; background: #3a3d45; border: none; padding: 0; position: relative; cursor: pointer; transition: background .15s; }
.toggle.on { background: #2ea86a; }
.toggle-knob { position: absolute; top: 2px; left: 2px; width: 18px; height: 18px; border-radius: 50%; background: #fff; transition: left .15s; }
.toggle.on .toggle-knob { left: 20px; }

.mai-live { background: #14161c; border: 1px solid #3a3320; border-radius: 12px; padding: 13px 16px; margin-bottom: 14px; }
.mai-live-top { display: flex; align-items: baseline; justify-content: space-between; gap: 10px; margin-bottom: 8px; flex-wrap: wrap; }
.mai-live-title { font-size: 14px; font-weight: 700; color: #d8ad48; display: inline-flex; align-items: center; gap: 7px; }
.mai-dot { width: 8px; height: 8px; border-radius: 50%; background: #2ec26b; box-shadow: 0 0 0 0 rgba(46,194,107,.6); animation: maipulse 1.8s infinite; }
@keyframes maipulse { 0% { box-shadow: 0 0 0 0 rgba(46,194,107,.5); } 70% { box-shadow: 0 0 0 6px rgba(46,194,107,0); } 100% { box-shadow: 0 0 0 0 rgba(46,194,107,0); } }
.mai-live-time { font-size: 11px; color: #8b909a; }
.mai-live-summary { font-size: 15px; font-weight: 600; color: #e8e9ec; line-height: 1.5; margin-bottom: 6px; }
.mai-live-body { font-size: 13px; color: #b9bdc4; line-height: 1.85; white-space: pre-wrap; word-break: break-word; }
.mk-actions { display: flex; align-items: center; gap: 10px; }
.clearbtn { background: transparent; border: 1px solid #4a2c2c; color: #c56a6a; font-size: 11px; padding: 3px 9px; border-radius: 6px; cursor: pointer; transition: .15s; }
.clearbtn:hover { border-color: #e05555; color: #e05555; background: rgba(224, 85, 85, 0.08); }
.srt { cursor: pointer; user-select: none; }
.srt:hover { color: #cfd3da; }
.srt.on { color: #6db5ff; }
.srt.on::after { content: ' ▼'; font-size: 9px; }
.hotbadge { margin-left: 5px; font-size: 11px; }
.srge-out { font-size: 11px; font-weight: 700; color: #f4a548; background: #2f2410; border-radius: 5px; padding: 1px 6px; }
.tpfunnel { background: #14161c; border-radius: 10px; padding: 12px 14px 13px; margin: 12px 0 4px; }
.tpf-title { font-size: 12px; color: #8b909a; margin-bottom: 10px; }
.tpf-row { display: flex; align-items: center; gap: 10px; margin-bottom: 8px; }
.tpf-row:last-child { margin-bottom: 0; }
.tpf-lbl { width: 62px; font-size: 12px; color: #c9cdd4; }
.tpf-bar { flex: 1; height: 18px; background: #1c1f27; border-radius: 5px; overflow: hidden; }
.tpf-bar i { display: block; height: 100%; background: #2e9d68; border-radius: 5px; }
.tpf-val { width: 112px; text-align: right; font-size: 12px; color: #e8e9ec; }
.tpf-val b { color: #4ec77e; }
.tppill { display: inline-block; font-size: 10px; color: #6b7078; border: 1px solid #2a2e37; border-radius: 4px; padding: 1px 5px; margin-right: 3px; }
.tppill.hit { background: #183a2a; color: #5fd39a; border-color: #1f5238; }
.tppct { font-style: normal; opacity: .72; }
.sorttabs { display: flex; gap: 8px; margin-bottom: 8px; }
.sorttabs button { background: #16181d; border: 1px solid #23262d; color: #b8bcc4; padding: 5px 12px; border-radius: 8px; cursor: pointer; font-size: 12px; }
.sorttabs button.active { background: #2a2410; border-color: #e0b341; color: #f4d774; }

/* tables */
.grid { width: 100%; border-collapse: collapse; font-size: 13px; }
.grid th { padding: 8px 10px; color: #8b909a; font-weight: 500; border-bottom: 1px solid #23262d; text-align: left; }
.grid th.r { text-align: right; } .grid th.rank { width: 36px; }
.grid th.sortable { cursor: pointer; user-select: none; white-space: nowrap; }
.grid th.sortable:hover { color: #d8ad48; }
.grid td { padding: 9px 10px; border-bottom: 1px solid #14161b; font-variant-numeric: tabular-nums; }
.grid td.r { text-align: right; } .grid td.rank { color: #5c616b; }
.grid tr.clickable { cursor: pointer; }
.grid tr.clickable:hover td { background: #14161b; }
.grid tr.selected td { background: #2a241018; }
.coin { font-weight: 600; }
.vol { color: #8b909a; }
.chip { display: inline-block; padding: 2px 8px; border-radius: 6px; font-weight: 600; font-variant-numeric: tabular-nums; }
.chip.long { background: #103a24; color: #2ec26b; } .chip.short { background: #3a1010; color: #ff5c5c; }
.score { font-weight: 700; }
footer { margin-top: 24px; font-size: 11px; color: #5c616b; line-height: 1.6; }
.loading { color: #8b909a; }

/* drawer */
.overlay { position: fixed; inset: 0; background: rgba(0,0,0,0.5); display: flex; justify-content: flex-end; z-index: 50; overscroll-behavior: contain; }
/* 彈窗開著時鎖住背景(首頁)滾動,避免滑動穿透 */
html.modal-lock, html.modal-lock body { overflow: hidden !important; }
.drawer { width: 460px; max-width: 92vw; height: 100%; overflow-y: auto; background: #0d0f13; border-left: 1px solid #23262d; padding: 20px 18px 48px; box-sizing: border-box; }
.close { position: sticky; top: 0; float: right; background: #16181d; border: 1px solid #23262d; color: #b8bcc4; width: 30px; height: 30px; border-radius: 8px; cursor: pointer; }
.drawer .card { margin-bottom: 14px; }
.drawer h3 { margin: 0 0 12px; font-size: 14px; font-weight: 600; } .drawer h3 .sub { font-size: 11px; color: #8b909a; }
.rationale.long { border-color: #2ec26b55; } .rationale.short { border-color: #ff5c5c55; }
.rationale-head { display: flex; align-items: center; gap: 8px; margin-bottom: 14px; }
.rationale-head h2 { font-size: 15px; margin: 0; flex: 1; font-weight: 600; }
.rationale-head .dot { width: 9px; height: 9px; border-radius: 50%; }
.dot.long { background: #2ec26b; } .dot.short { background: #ff5c5c; } .dot.neutral { background: #8b909a; }
.badge { font-size: 20px; font-weight: 800; border-radius: 10px; padding: 6px 12px; display: flex; flex-direction: column; align-items: center; line-height: 1; }
.badge small { font-size: 10px; font-weight: 600; margin-top: 2px; }
.badge.long { background: #103a24; color: #2ec26b; } .badge.short { background: #3a1010; color: #ff5c5c; } .badge.neutral { background: #1f2229; color: #b8bcc4; }
.rationale-row { display: grid; grid-template-columns: 64px auto 1fr; gap: 8px; align-items: center; padding: 6px 0; font-size: 12px; }
.rl-label { color: #8b909a; } .rl-text { color: #c8ccd4; }
.tag { font-size: 11px; padding: 2px 8px; border-radius: 6px; justify-self: start; white-space: nowrap; }
.tag.long { background: #103a24; color: #2ec26b; } .tag.short { background: #3a1010; color: #ff5c5c; } .tag.neutral { background: #1f2229; color: #c8ccd4; }
.stats { display: grid; grid-template-columns: 1fr 1fr; gap: 10px; margin-bottom: 14px; }
.stat { background: #14161b; border: 1px solid #23262d; border-radius: 12px; padding: 12px 14px; }
.stat.span2 { grid-column: span 2; }
.stat-k { font-size: 11px; color: #8b909a; margin-bottom: 6px; }
.stat-v { font-size: 18px; font-weight: 700; font-variant-numeric: tabular-nums; }
.dots { display: flex; gap: 4px; }
.seg { flex: 1; height: 12px; border-radius: 3px; background: #23262d; }
.seg.on.long { background: #2ec26b; } .seg.on.short { background: #ff5c5c; } .seg.on.neutral { background: #8b909a; }
.bd-row { display: grid; grid-template-columns: 84px 1fr auto; gap: 8px; align-items: center; padding: 8px 0; border-bottom: 1px solid #1c1f25; font-size: 12px; }
.bd-row:last-child { border-bottom: none; }
.bd-label { font-weight: 600; } .bd-note { color: #8b909a; }
.bd-score { font-weight: 700; font-variant-numeric: tabular-nums; justify-self: end; }
.bd-row.info { opacity: 0.55; }
.bd-score.muted { font-weight: 500; font-size: 11px; color: #8b909a; border: 1px solid #2a2e36; border-radius: 5px; padding: 1px 6px; }
.bd-row.total { margin-top: 4px; border-top: 1px solid #23262d; padding-top: 10px; }
.related { display: grid; grid-template-columns: repeat(auto-fill, minmax(64px, 1fr)); gap: 8px; }
.rc { background: #0d0f13; border: 1px solid #23262d; border-radius: 10px; padding: 8px 4px; cursor: pointer; text-align: center; }
.rc:hover { border-color: #e0b341; }
.rc-coin { font-size: 12px; font-weight: 700; }
.rc-chg { font-size: 11px; margin: 3px 0; font-variant-numeric: tabular-nums; }
.rc-score { font-size: 11px; font-weight: 700; border-radius: 5px; padding: 1px 0; }
.rc-score.long { background: #103a24; } .rc-score.short { background: #3a1010; } .rc-score.neutral { background: #1f2229; }
</style>

<style>
/* ---- JMCH 登入 / 註冊 ----
   首頁已改為公開瀏覽,原本的全屏登入牆(.authgate)已移除;這組樣式現在
   改用於登入/註冊彈窗(.authmodal),掛在既有的 .overlay 底下。 */
/* .overlay 原本是給右側抽屜用的(justify-content:flex-end),彈窗要置中 */
.overlay-center { justify-content: center; align-items: center; padding: 16px; }
.authmodal { position: relative; max-height: 88vh; overflow-y: auto; }
.pwtitle { text-align: center; color: #e6e8ec; font-size: 16px; font-weight: 600; margin: 4px 0 14px; }
.authx { position: absolute; top: 8px; right: 10px; }
.authcard {
  width: 100%; max-width: 380px;
  background: #14161c; border: 1px solid #2a2620;
  border-radius: 16px; padding: 28px 24px 24px;
  box-shadow: 0 20px 60px rgba(0,0,0,.5);
  display: flex; flex-direction: column; gap: 12px;
}
.authlogo { width: 190px; margin: 0 auto 2px; display: block; }
.authslogan { text-align: center; margin: -6px 0 8px; font-size: 12px; letter-spacing: 1px;
  color: #b9902f; font-weight: 600; }
.authtabs { display: flex; gap: 8px; margin-bottom: 4px; }
.authtabs button {
  flex: 1; padding: 9px 0; border-radius: 9px; cursor: pointer;
  background: #1b1e25; border: 1px solid #2a2e37; color: #8b909a; font-weight: 700;
}
.authtabs button.on { background: linear-gradient(180deg, #d8ad48, #b8862a); color: #201800; border-color: #d8ad48; }
.authin {
  width: 100%; box-sizing: border-box; padding: 11px 12px; border-radius: 9px;
  background: #0f1116; border: 1px solid #2a2e37; color: #e8e9ec; font-size: 14px;
}
.authin:focus { outline: none; border-color: #d8ad48; }
.authfile {
  display: block; padding: 11px 12px; border-radius: 9px; cursor: pointer; text-align: center;
  background: #0f1116; border: 1px dashed #4a412a; color: #b9902f; font-size: 13px;
}
.authbtn {
  margin-top: 4px; padding: 11px 0; border: none; border-radius: 10px; cursor: pointer;
  background: linear-gradient(180deg, #e6bd54, #c2902e); color: #201800; font-weight: 800; font-size: 15px;
}
.authbtn:hover { filter: brightness(1.05); }
.authmsg { text-align: center; color: #8b909a; padding: 20px 0; }
.authnote { text-align: center; color: #e8b84b; background: #2a2410; border: 1px solid #4a412a;
  border-radius: 8px; padding: 8px; font-size: 13px; }
.autherr { color: #ef6b6b; font-size: 13px; text-align: center; }
.authok { color: #34d399; font-size: 13px; text-align: center; line-height: 1.5; }
.authhint { color: #6b7078; font-size: 11px; text-align: center; margin: 2px 0 0; line-height: 1.5; }
</style>

<style>
/* ---- admin review (Feature 2) ---- */
.reviewgrid { display: grid; grid-template-columns: repeat(auto-fill, minmax(260px, 1fr)); gap: 12px; }
.reviewcard { display: flex; gap: 10px; background: #0f1116; border: 1px solid #2a2e37; border-radius: 10px; padding: 10px; }
.reviewproof { width: 92px; height: 92px; flex: none; border-radius: 8px; overflow: hidden; cursor: zoom-in; background: #05060a; border: 1px solid #23262d; }
.reviewproof img { width: 100%; height: 100%; object-fit: cover; }
.reviewproof.empty { display: flex; align-items: center; justify-content: center; font-size: 11px; color: #6b7078; cursor: default; }
/* VIP 申請的兩張證明縮圖 */
.vipproofs { display: flex; gap: 6px; flex: none; }
.vipproof { position: relative; width: 92px; height: 92px; border-radius: 8px; overflow: hidden; cursor: zoom-in; background: #05060a; border: 1px solid #23262d; }
.vipproof img { width: 100%; height: 100%; object-fit: cover; }
.vplabel { position: absolute; left: 0; right: 0; bottom: 0; font-size: 10px; text-align: center; padding: 2px 0; background: rgba(0,0,0,.6); color: #c8ccd4; }
.vipproof.empty { cursor: default; display: flex; align-items: center; justify-content: center; }
.vpnone { font-size: 11px; color: #6b7078; }
.reviewinfo { flex: 1; min-width: 0; display: flex; flex-direction: column; gap: 3px; }
.ri-name { font-weight: 800; color: #e8e9ec; }
.ri-row { font-size: 12px; color: #9aa0ac; }
.reviewact { margin-top: auto; display: flex; gap: 6px; padding-top: 6px; }
.okbtn { flex: 1; padding: 6px 0; border: none; border-radius: 7px; cursor: pointer; background: #17643c; color: #d4f7e2; font-weight: 700; }
.nobtn { flex: 1; padding: 6px 0; border: none; border-radius: 7px; cursor: pointer; background: #5a1f1f; color: #f7d4d4; font-weight: 700; }
.proofthumb { width: 34px; height: 34px; object-fit: cover; border-radius: 6px; cursor: zoom-in; border: 1px solid #23262d; }
.proofbox { display: flex; align-items: center; justify-content: center; background: rgba(0,0,0,.85); z-index: 9998; }
.cfg-sel { max-width: 200px; }
.prooffull { max-width: 90vw; max-height: 82vh; border-radius: 8px; box-shadow: 0 10px 40px rgba(0,0,0,.6); cursor: zoom-out; }
.proofclose { position: fixed; z-index: 9999; cursor: pointer;
  top: calc(12px + env(safe-area-inset-top)); right: calc(12px + env(safe-area-inset-right));
  width: 44px; height: 44px; border-radius: 50%; border: none;
  background: rgba(255,255,255,.14); color: #fff; font-size: 22px; line-height: 1;
  display: flex; align-items: center; justify-content: center; }
.proofclose:active { background: rgba(255,255,255,.28); }
.qtag.warn { background: #4a3a10; color: #e8b84b; }
.qtag.bad { background: #4a1414; color: #ef8a8a; }
.regbtn.on { background: linear-gradient(180deg, #d8ad48, #b8862a); color: #201800; border-color: #d8ad48; }
/* toggle switch (啟用/停用) */
.switch { position: relative; display: inline-block; width: 42px; height: 22px; cursor: pointer; }
.switch input { opacity: 0; width: 0; height: 0; }
.sw-track { position: absolute; inset: 0; border-radius: 22px; background: #5a1f1f; transition: .2s; }
.sw-track::before { content: ''; position: absolute; width: 16px; height: 16px; left: 3px; top: 3px; border-radius: 50%; background: #fff; transition: .2s; }
.switch input:checked + .sw-track { background: #17643c; }
.switch input:checked + .sw-track::before { transform: translateX(20px); }
</style>

<style>
/* ---- articles (Feature 3) ---- */
.artgrid { display: grid; grid-template-columns: repeat(auto-fill, minmax(220px, 1fr)); gap: 14px; }
.artcard { background: #14161c; border: 1px solid #23262d; border-radius: 12px; overflow: hidden; cursor: pointer; transition: .15s; }
.artcard:hover { border-color: #d8ad48; transform: translateY(-2px); }
.artcard.pinned { border-color: #d8ad48; }
.artcard-cover { position: relative; height: 130px; background: #0b0c0f; display: flex; align-items: center; justify-content: center; }
.artcard-cover img { width: 100%; height: 100%; object-fit: cover; }
.artcard-cover span { color: #3a3222; font-weight: 900; font-size: 24px; letter-spacing: 2px; }
.pinbadge { position: absolute; top: 6px; left: 6px; background: #d8ad48; color: #14161c; font-size: 12px; font-weight: 700; padding: 1px 5px; border-radius: 5px; }
.artcard-body { padding: 10px 12px; }
.artcard-title { font-weight: 800; color: #e8e9ec; line-height: 1.35; overflow-wrap: break-word; }
.artcard-foot { display: flex; align-items: center; justify-content: space-between; margin-top: 6px; }
.artcard-date { font-size: 11px; color: #6b7078; }
.pinbtn { background: transparent; border: 1px solid #3a3d45; color: #9aa0a8; font-size: 11px; padding: 2px 8px; border-radius: 6px; cursor: pointer; transition: .15s; }
.pinbtn:hover { border-color: #d8ad48; color: #d8ad48; }
.pinbtn.on { background: #d8ad48; border-color: #d8ad48; color: #14161c; font-weight: 700; }
.arttags { display: flex; flex-wrap: wrap; gap: 5px; margin: 6px 0; }
.arttag { font-size: 11px; padding: 1px 8px; border-radius: 10px; background: #2a2410; color: #e8b84b; }
.backbtn { background: none; border: none; color: #8b909a; cursor: pointer; font-size: 13px; margin-bottom: 10px; }
.artpost { max-width: 760px; margin: 0 auto; }
.artcover { width: 100%; border-radius: 12px; margin-bottom: 14px; }
.arttitle { font-size: 26px; color: #f0f1f4; margin: 4px 0 8px; overflow-wrap: break-word; }
.artblock { margin: 12px 0; }
.arttext { color: #cdd0d6; line-height: 1.85; white-space: pre-wrap; overflow-wrap: break-word; word-break: break-word; }
.artimg { width: 100%; border-radius: 10px; }
.artadmin { display: flex; gap: 8px; margin-top: 20px; border-top: 1px solid #23262d; padding-top: 14px; }
/* editor */
.arteditor { width: 100%; max-width: 640px; max-height: 90vh; overflow-y: auto; background: #14161c;
  border: 1px solid #2a2e37; border-radius: 14px; padding: 18px; display: flex; flex-direction: column; gap: 8px; }
.ae-head { display: flex; justify-content: space-between; align-items: center; }
.ae-head h3 { margin: 0; }
.ae-label { font-size: 12px; color: #8b909a; margin-top: 6px; }
.ae-cover { display: flex; gap: 10px; align-items: center; }
.ae-cover img { width: 120px; height: 70px; object-fit: cover; border-radius: 8px; }
.ae-block { border: 1px solid #23262d; border-radius: 10px; padding: 8px; background: #0f1116; }
.ae-block-tools { display: flex; align-items: center; gap: 6px; margin-bottom: 6px; }
.ae-btype { font-size: 11px; color: #b9902f; font-weight: 700; margin-right: auto; }
/* 圖示鈕(↑↓✕)維持 ~26px 方形;文字鈕(儲存/刷新/載入目前…)靠 min-width+padding 自動撐寬,不再被 26px 固定寬截掉 */
.minibtn { min-width: 26px; height: 24px; padding: 0 8px; font-size: 11px; line-height: 1; border: 1px solid #2a2e37; background: #1b1e25; color: #cdd0d6; border-radius: 6px; cursor: pointer; }
.minibtn.del { color: #ef8a8a; }
.ae-textarea { width: 100%; box-sizing: border-box; min-height: 80px; resize: vertical; background: #0b0c0f;
  border: 1px solid #2a2e37; border-radius: 8px; color: #e8e9ec; padding: 8px; font: inherit; }
.ae-imgblock { display: flex; gap: 10px; align-items: center; }
.ae-imgblock img { width: 120px; height: 70px; object-fit: cover; border-radius: 8px; }
.ae-addrow { display: flex; gap: 8px; margin-top: 4px; }
.ae-foot { display: flex; gap: 8px; margin-top: 10px; }
.ae-foot .authbtn { flex: 1; }
</style>

<style>
/* ---- social bar + floating QR + admin config (Feature 4) ---- */
footer { padding: 18px 0 30px; text-align: center; }
.socialbar { display: flex; justify-content: center; gap: 12px; margin-bottom: 12px; }
.social { width: 40px; height: 40px; border-radius: 50%; display: flex; align-items: center; justify-content: center;
  color: #fff; font-weight: 900; font-size: 18px; text-decoration: none; transition: .15s; }
.social:hover { transform: translateY(-3px) scale(1.08); }
.foot-note { color: #6b7078; font-size: 12px; margin: 0; }
.qrfloat { position: fixed; right: 18px; bottom: 18px; z-index: 500; background: #fff; border-radius: 12px;
  padding: 8px 8px 4px; box-shadow: 0 8px 30px rgba(0,0,0,.4); text-align: center; }
.qrfloat img { width: 96px; height: 96px; display: block; border-radius: 6px; }
.qrcap { font-size: 11px; color: #333; font-weight: 700; }
.qrclose { position: absolute; top: -8px; right: -8px; width: 22px; height: 22px; border-radius: 50%; border: none;
  background: #333; color: #fff; cursor: pointer; font-size: 12px; line-height: 1; }
.cfg-row { display: flex; align-items: center; gap: 10px; margin: 8px 0; flex-wrap: wrap; }
.cfg-k { width: 100px; color: #8b909a; font-size: 13px; }
.cfg-logo { height: 34px; }
.cfg-qr { height: 54px; border-radius: 6px; }
.cfg-file { display: inline-block; width: auto; padding: 6px 12px; }
.cfg-sub { color: #b9902f; margin: 14px 0 6px; font-size: 14px; }
.cfg-social { display: flex; gap: 8px; margin: 6px 0; align-items: center; }
.cfg-social select { background: #0f1116; border: 1px solid #2a2e37; color: #e8e9ec; border-radius: 8px; padding: 8px; }
.cfg-social .authin { flex: 1; }
</style>

<style>
.delbtn { background: #3a1414; border: 1px solid #5a1f1f; color: #ef8a8a; border-radius: 6px; padding: 4px 9px; cursor: pointer; }
.delbtn:hover { background: #5a1f1f; }
</style>

<style>
/* ---- toast prompt ---- */
/* in-app 確認框:z-index 高於 toast(10000)以外的所有層,確保永遠點得到 */
.cfm-mask { position: fixed; inset: 0; z-index: 10001; background: rgba(0,0,0,.6);
  display: flex; align-items: center; justify-content: center; padding: 24px; }
.cfm-box { background: #161a21; border: 1px solid #2a2f3a; border-radius: 14px;
  padding: 22px 20px 16px; max-width: 340px; width: 100%; box-shadow: 0 12px 40px rgba(0,0,0,.5); }
.cfm-msg { margin: 0 0 18px; font-size: 15px; line-height: 1.6; color: #e8eaee; text-align: center; }
.cfm-btns { display: flex; gap: 10px; }
.cfm-btns button { flex: 1; padding: 11px 0; border-radius: 9px; font-size: 14px; font-weight: 700; cursor: pointer; border: 1px solid #2a2f3a; }
.cfm-cancel { background: #21262f; color: #b8bcc4; }
.cfm-ok { background: #2f6ad9; color: #fff; border-color: transparent; }
.cfm-ok.danger { background: linear-gradient(180deg, #d24444, #a52a2a); }
.toast { position: fixed; top: 22px; left: 50%; transform: translateX(-50%); z-index: 10000;
  padding: 12px 22px; border-radius: 10px; font-weight: 700; font-size: 14px; color: #fff;
  box-shadow: 0 8px 30px rgba(0,0,0,.45); max-width: 88vw; text-align: center; }
.toast.ok { background: linear-gradient(180deg, #1c8a54, #146b40); }
.toast.err { background: linear-gradient(180deg, #c23b3b, #9a2727); }
.toastfade-enter-active, .toastfade-leave-active { transition: opacity .25s, transform .25s; }
.toastfade-enter-from, .toastfade-leave-to { opacity: 0; transform: translate(-50%, -12px); }
</style>

<style>
/* ---- help bubble (?) ---- */
.help { display: inline-flex; align-items: center; justify-content: center; width: 17px; height: 17px;
  border-radius: 50%; background: #2a2e37; color: #b9902f; font-size: 11px; font-weight: 800;
  cursor: help; margin-left: 6px; position: relative; vertical-align: middle; outline: none; user-select: none; }
.help:hover { background: #3a3f4a; }
.help-pop { display: none; position: absolute; top: 24px; left: 0; z-index: 300; width: min(320px, 80vw);
  background: #1b1e25; border: 1px solid #3a3f4a; border-radius: 8px; padding: 10px 12px;
  font-size: 12px; font-weight: 400; line-height: 1.65; color: #cdd0d6; text-align: left; white-space: normal;
  box-shadow: 0 10px 34px rgba(0,0,0,.55); }
.help-pop b { color: #e8b84b; }
/* desktop mouse: show on hover. touch/click: toggle via .open (JS) so tapping
   elsewhere closes it (mobile :hover would otherwise stick until re-render). */
@media (hover: hover) { .help:hover .help-pop { display: block; } }
.help.open .help-pop { display: block; }
.mk-head .help, h2 .help, h3 .help { font-weight: 800; }
</style>

<style>
/* ---- 大盤方向 (BTC/ETH EMA bias, EMA-strategy page) ---- */
.mkt-bias { display: flex; align-items: stretch; flex-wrap: wrap; gap: 10px; margin: 0 0 14px;
  padding: 12px 14px; background: #14171d; border: 1px solid #262b34; border-radius: 10px; }
.mkt-label { display: inline-flex; align-items: center; align-self: center; font-size: 13px; font-weight: 700;
  color: #8b909a; margin-right: 4px; }
.mkt-chip { display: inline-flex; flex-direction: column; gap: 2px; padding: 8px 14px; border-radius: 8px;
  background: #1b1e25; border: 1px solid #2f3540; min-width: 128px; }
.mkt-chip.long { border-color: #1f7a4d; background: #10261c; }
.mkt-chip.short { border-color: #8a3030; background: #2a1414; }
.mkt-chip.na { opacity: .7; }
.mkt-coin { font-size: 14px; font-weight: 800; color: #e8eaed; }
.mkt-dir { font-size: 15px; font-weight: 800; }
.mkt-chip.long .mkt-dir { color: #35d07f; }
.mkt-chip.short .mkt-dir { color: #ff5c5c; }
.mkt-chip.na .mkt-dir { color: #8b909a; }
.mkt-sub { font-size: 11px; color: #8b909a; }
.mkt-home { margin: 12px 0 14px; }
.mkt-chip.mkt-main { min-width: 132px; border-width: 2px; }
.mkt-chip.mkt-main .mkt-coin { color: #ffd479; }
</style>

<style>
/* ---- admin CSV export button (strategy tabs) ---- */
.csvbtn { margin-left: auto; background: #17321f; border: 1px solid #2f7a4d; color: #7fe0a6;
  padding: 5px 12px; border-radius: 8px; cursor: pointer; font-size: 12px; font-weight: 700; white-space: nowrap; }
.csvbtn:hover { background: #1f4a2c; }
.exitbtn { background: #3a1010; border: 1px solid #7a2f2f; color: #ff9a9a; padding: 4px 10px;
  border-radius: 7px; cursor: pointer; font-size: 12px; font-weight: 700; white-space: nowrap; }
.exitbtn:hover { background: #4a1616; }
</style>

<style>
/* ================= responsive / mobile ================= */

/* tablet: stack the home hero + wide option grids */
@media (max-width: 820px) {
  .cards { grid-template-columns: 1fr; }
  .opt-metrics { grid-template-columns: repeat(2, 1fr); }
  .opt-walls { grid-template-columns: 1fr; }
}

/* phones */
@media (max-width: 640px) {
  html, body { overflow-x: hidden; }

  /* top bar: wrap, drop the decorative search box, let controls flow to row 2 */
  .topbar { flex-wrap: wrap; gap: 8px 10px;
    padding: calc(8px + env(safe-area-inset-top)) calc(12px + env(safe-area-inset-right)) 8px calc(12px + env(safe-area-inset-left)); }
  .topbar .search { display: none; }
  .tickers { gap: 12px; font-size: 12px; }
  .topmeta { margin-left: 0; width: 100%; flex-wrap: wrap; gap: 6px; }
  .topmeta .brand { display: none; }
  .regbtn { padding: 4px 8px; font-size: 11px; }

  /* page gutter */
  .wrap { padding: 12px 12px 56px; }

  /* nav chips a touch tighter */
  .mainnav { gap: 6px; margin: 6px 0 12px; }
  .navrow { gap: 8px; }
  .navrow + .navrow { padding-top: 6px; }
  .navgroup { flex-basis: 30px; font-size: 10.5px; padding-top: 7px; }
  .navbtns { gap: 6px; }
  .mainnav button { padding: 6px 11px; font-size: 12px; }

  /* section headers wrap instead of squashing */
  .mk-head { flex-wrap: wrap; gap: 4px 8px; }
  .csvbtn { margin-left: 0; }

  /* wide tables scroll horizontally inside their own section/card */
  .grid { display: block; overflow-x: auto; white-space: nowrap; -webkit-overflow-scrolling: touch; }
  .grid th, .grid td { padding: 7px 8px; }

  /* stat tiles: 2-up */
  .pstats { grid-template-columns: repeat(2, 1fr); gap: 8px; }

  /* 大盤方向: label on its own line, chips share the row */
  .mkt-label { width: 100%; margin: 0 0 2px; }
  .mkt-chip { flex: 1 1 130px; min-width: 0; }

  /* risk / warning strips: tighter padding */
  .riskbar, .ddbanner { padding: 7px 12px; }

  /* floating QR smaller so it doesn't cover content */
  .qrfloat { right: 10px; bottom: 10px; padding: 6px 6px 3px; }
  .qrfloat img { width: 72px; height: 72px; }

  /* keep the ? popover inside the viewport */
  .help-pop { width: min(280px, 78vw); }

  /* article hero title down a notch */
  .arttitle { font-size: 21px; }
}

/* very narrow */
@media (max-width: 380px) {
  .mainnav button { padding: 5px 9px; font-size: 11.5px; }
  .authcard { padding: 22px 16px 18px; }
  .tickers .tk { font-size: 11px; }
}
</style>

<style>
/* ---- admin user filters ---- */
.userfilter { display: flex; align-items: center; gap: 6px; flex-wrap: wrap; margin: 4px 0 12px; }
.userfilter .tf-label { font-size: 12px; color: #8b909a; margin: 0 2px 0 6px; }
.userfilter .tf-label:first-child { margin-left: 0; }
.userfilter button { background: #16181d; border: 1px solid #23262d; color: #c8cdd6;
  padding: 4px 11px; border-radius: 8px; cursor: pointer; font-size: 12px; }
.userfilter button.on { background: #2a2410; border-color: #e0b341; color: #f4d774; }
</style>

<style>
/* ---- admin user date-range inputs ---- */
.userfilter .datein { background: #0d0f13; border: 1px solid #2a2d35; color: #e8eaed;
  border-radius: 7px; padding: 3px 8px; font-size: 12px; color-scheme: dark; }
.userfilter .tf-sep { color: #8b909a; font-size: 12px; }
</style>

<style>
/* ---- register: conditions note + Bitunix referral CTA ---- */
.regcond { display: flex; flex-direction: column; gap: 4px; background: #2a2410;
  border: 1px solid #4a412a; border-radius: 10px; padding: 10px 12px; font-size: 12.5px;
  color: #cdd0d6; line-height: 1.6; }
.regcond b { color: #e8b84b; font-size: 13px; }
.bitunix-cta { display: block; text-align: center; padding: 12px 10px; border-radius: 10px;
  background: linear-gradient(180deg, #e6bd54, #c2902e); color: #201800; font-weight: 800;
  font-size: 14px; text-decoration: none; box-shadow: 0 4px 16px rgba(216,173,72,.25); }
.bitunix-cta:hover { filter: brightness(1.06); }
</style>

<style>
/* ---- 登入成功 使用須知 modal ---- */
.welcomeov { justify-content: center; align-items: center; }
.welcomebox { width: min(420px, 92vw); max-height: 86vh; overflow-y: auto;
  background: #14161c; border: 1px solid #4a412a; border-radius: 16px;
  padding: 22px 20px; display: flex; flex-direction: column; gap: 12px;
  box-shadow: 0 20px 60px rgba(0,0,0,.55); }
.welcomebox h3 { margin: 0; color: #e8b84b; text-align: center; font-size: 17px; }
.noticebox { width: min(440px, 92vw); max-height: 86vh; overflow-y: auto; background: #14161c; border: 1px solid #4a412a; border-radius: 16px; padding: 22px 20px; display: flex; flex-direction: column; gap: 14px; box-shadow: 0 20px 60px rgba(0,0,0,.55); }
.nb-title { margin: 0; color: #e8b84b; text-align: center; font-size: 17px; }
.nb-text { background: #0f1116; border: 1px solid #2a2e37; border-radius: 10px; padding: 12px 14px; font-size: 14px; color: #cdd0d6; line-height: 1.75; white-space: pre-wrap; word-break: break-word; }
.nb-dont { display: flex; align-items: center; gap: 7px; font-size: 12.5px; color: #8b909a; cursor: pointer; }
.nb-dont input { width: 15px; height: 15px; }
.nb-edit { min-height: 120px; resize: vertical; line-height: 1.6; padding: 8px 10px; font-family: inherit; }
.wc-sec { background: #0f1116; border: 1px solid #2a2e37; border-radius: 10px; padding: 10px 12px; }
.wc-title { color: #e8b84b; font-weight: 800; font-size: 14px; margin-bottom: 6px; }
.wc-sec p { margin: 3px 0; font-size: 13px; color: #cdd0d6; line-height: 1.7; }
.wc-sec b { color: #e8b84b; }
</style>

<style>
.wc-link { color: #e8b84b; font-weight: 700; text-decoration: underline; }
.wc-link:hover { filter: brightness(1.15); }
</style>

<style>
/* ---- social brand logos ---- */
.social-svg { display: inline-flex; align-items: center; justify-content: center; }
.social-svg svg { display: block; }
.cfg-ico { flex: none; width: 30px; height: 30px; border-radius: 50%; display: inline-flex;
  align-items: center; justify-content: center; color: #fff; font-weight: 900; font-size: 15px; }
.cfg-ico svg { width: 17px; height: 17px; display: block; }
</style>

<!-- ============ optimize:黑金表面 skin(置於檔尾,確保覆蓋原生規則)============ -->
<style>
.card, .chart-card{ background:var(--c-surf); border:1px solid var(--c-line); border-radius:var(--r-lg); }
.grid th{ color:var(--c-mut); border-bottom:1px solid var(--c-line2); font-family:var(--f-disp);
  font-size:10.5px; letter-spacing:1px; text-transform:uppercase; }
.grid td{ border-bottom:1px solid var(--c-line); }
.grid tbody tr:hover td{ background:var(--c-surf2); }
.long{ color:var(--c-up); } .short{ color:var(--c-dn); }
/* 頂欄控制項 */
.tk{ background:var(--c-surf); border:1px solid var(--c-line); border-radius:var(--r-md); }
.search{ background:var(--c-bg2); border:1px solid var(--c-line); border-radius:var(--r-md); }
.regbtn{ background:var(--c-bg2); border:1px solid var(--c-line); border-radius:var(--r-sm); color:var(--c-mut); }
.regbtn.on{ color:var(--c-gold-b); border-color:var(--c-gold-d); background:var(--c-gold-soft); }
.regbtn.login{ background:linear-gradient(135deg,var(--c-gold-b),var(--c-gold)); color:#161206; border:none; font-weight:700; }
.userchip{ background:var(--c-gold-soft); border:1px solid var(--c-gold-d); border-radius:var(--r-md); }
.userchip em{ font-family:var(--f-disp); color:var(--c-gold); }
/* 大盤方向 */
.mkt-chip{ border:1px solid var(--c-line); background:var(--c-bg2); border-radius:var(--r-sm); }
.mkt-chip.long{ border-color:rgba(55,214,138,.4); } .mkt-chip.short{ border-color:rgba(255,92,108,.4); }
/* 整點分析 */
.mai-live{ background:var(--c-surf); border:1px solid var(--c-line); border-radius:var(--r-lg); }
.mai-live-title, .mai-live-summary{ font-family:var(--f-disp); }
.mai-dot{ background:var(--c-gold); box-shadow:0 0 8px var(--c-gold); }
/* 推薦列 */
.rec-head{ font-family:var(--f-disp); }
.rec-row{ border:1px solid var(--c-line); background:var(--c-bg2); border-radius:var(--r-sm); }
.rec-row.featured{ border-color:var(--c-gold-d); }
.bars .bar.long{ background:var(--c-up); } .bars .bar.short{ background:var(--c-dn); }
.qtag.hq{ background:rgba(232,184,75,.16); color:var(--c-gold-b); }
.qtag.good{ background:var(--c-up-bg); color:var(--c-up); }
/* 山寨季 */
.gauge-title, .gauge-label{ font-family:var(--f-disp); }
/* 分頁 / 篩選鈕 */
.timefilter button, .sorttabs button{ background:var(--c-bg2); border:1px solid var(--c-line); border-radius:var(--r-sm); color:var(--c-mut); }
.timefilter button.on, .sorttabs button.active{ color:#161206; background:linear-gradient(135deg,var(--c-gold-b),var(--c-gold)); border-color:var(--c-gold); font-weight:700; }
.navbadge{ background:var(--c-gold-soft); color:var(--c-gold); }
/* 彈窗 / 表單 */
.authcard, .refbox, .welcomebox, .authmodal{ background:var(--c-surf); border:1px solid var(--c-line2); border-radius:var(--r-xl); }
.authin{ background:var(--c-bg2); border:1px solid var(--c-line2); border-radius:var(--r-md); color:var(--c-txt); }
.authbtn{ background:linear-gradient(135deg,var(--c-gold-b),var(--c-gold)); color:#161206; border:none; border-radius:12px; font-weight:700; font-family:var(--f-disp); }
.toast{ border-radius:var(--r-md); font-weight:600; }
</style>

<!-- ============ optimize:首頁版面(8:2 交戰+山寨季、5:5 做多做空)============ -->
<style>
.home-hero{ display:grid; grid-template-columns:minmax(0,1fr) 240px; gap:14px; align-items:stretch; margin-bottom:14px; }
.home-hero > .gauge{ display:flex; flex-direction:column; align-items:center; justify-content:center; }
.cards.recs2{ display:grid; grid-template-columns:1fr 1fr; gap:14px; }
.mkt-bias.mkt-home{ border:1px solid var(--c-gold-d); border-radius:var(--r-lg);
  background:linear-gradient(120deg,rgba(232,184,75,.06),var(--c-surf) 55%); padding:12px 16px; }
@media (max-width:1024px){ .cards.recs2{ grid-template-columns:1fr 1fr; } }
@media (max-width:768px){ .home-hero{ grid-template-columns:1fr; } .cards.recs2{ grid-template-columns:1fr; } }
</style>

<!-- ============ optimize:修正內容區偏移(蓋過原生 .wrap margin:auto)============ -->
<style>
.mainnav{ box-sizing:border-box; }  /* 側欄外寬 = var(--side-w),與內容偏移對齊 */
@media (min-width:769px){
  /* 內容自適應撐寬:上限拉高到 1680(原 1240 會在寬螢幕右側留一大塊空白),
     窄於上限時 100% 填滿側欄右側;超寬螢幕才留少量邊距,避免內容過度拉伸。 */
  .wrap{ margin-left:var(--side-w) !important; margin-right:auto !important; max-width:1680px; padding-right:28px; }
  .topbar{ margin-left:var(--side-w) !important; }
  /* 頂部跑馬燈警示條與風險列也是滿版,必須讓開側欄,否則左段被固定側欄蓋住 */
  .ddbanner, .riskbar{ margin-left:var(--side-w) !important; }
}
</style>

<!-- ============ optimize:內頁 bespoke 元件 skin(策略統計/明細抽屜/漏斗/區塊標題)============ -->
<style>
/* 區塊標題 / 計數 */
.psub{ font-family:var(--f-disp); font-weight:700; }
.mk-head h2{ font-family:var(--f-disp); }
.mk-count{ color:var(--c-mut2); font-family:var(--f-mono); font-size:11px; }
/* 統計磚(策略 pstats + 明細 stats)*/
.pstats, .stats{ display:grid; gap:12px; }
.pstat, .stats .stat{ background:var(--c-bg2); border:1px solid var(--c-line); border-radius:var(--r-md); padding:12px 14px; }
.pstat .stat-k, .stats .stat-k{ font-size:11px; color:var(--c-mut); letter-spacing:.5px; }
.pstat .stat-v, .stats .stat-v{ font-family:var(--f-mono); font-weight:700; font-size:22px; letter-spacing:-.5px; }
/* 止盈漏斗 */
.tpfunnel{ background:var(--c-surf); border:1px solid var(--c-line); border-radius:var(--r-lg); }
.tpf-title{ font-family:var(--f-disp); color:var(--c-gold); }
.tpf-bar{ background:#20242f; border-radius:5px; }
.tpf-bar i{ background:linear-gradient(90deg,var(--c-gold-d),var(--c-gold)); border-radius:5px; }
/* 幣種明細抽屜 */
.drawer{ background:var(--c-surf); border-left:1px solid var(--c-line2); }
.rationale{ border-radius:var(--r-lg); }
.rationale-head h2{ font-family:var(--f-disp); }
.badge{ font-family:var(--f-disp); }
.bd-row{ border-bottom:1px solid var(--c-line); }
.bd-label{ font-family:var(--f-disp); }
.bd-score{ font-family:var(--f-mono); }
.related .rc{ background:var(--c-bg2); border:1px solid var(--c-line); border-radius:var(--r-sm); }
.rc-coin{ font-family:var(--f-disp); }
/* 清算 / 板塊 / 雷達 摘要 */
.liqbox, .liqsum{ background:var(--c-bg2); border:1px solid var(--c-line); border-radius:var(--r-md); }
.sec-summary{ background:var(--c-bg2); border:1px solid var(--c-line); border-radius:var(--r-md); }
.sec-summary b{ font-family:var(--f-disp); }
.ignite{ font-family:var(--f-mono); font-weight:700; }
/* 確認框 */
.cfm-box{ background:var(--c-surf); border:1px solid var(--c-line2); border-radius:var(--r-xl); }
.cfm-ok{ background:linear-gradient(135deg,var(--c-gold-b),var(--c-gold)); color:#161206; border:none; font-family:var(--f-disp); font-weight:700; }
</style>

<!-- ============ optimize:首頁依 mock 重排(topgrid / 多空推薦 top-3 / 策略前三名)============ -->
<style>
/* ROW1:大盤方向 | 多空推薦 */
.topgrid{ display:grid; grid-template-columns:minmax(250px,.8fr) minmax(0,1.35fr); gap:14px; align-items:stretch; margin-bottom:14px; }
.topgrid > .mkt-bias.mkt-col{ flex-direction:column; align-items:stretch; justify-content:center; gap:10px; margin:0; }
/* column 模式:chip 自然高、佔滿寬 —— 覆蓋手機 media query 的 flex:1 1 130px(在直向會變成每格最少 130px 高)*/
.topgrid > .mkt-bias.mkt-col .mkt-chip{ flex:0 0 auto; min-width:0; width:auto; margin:0; }
.topgrid > .mkt-bias.mkt-col .mkt-label{ margin:0 0 2px; }
.eyebrow{ font-family:var(--f-disp); font-size:10px; letter-spacing:2px; text-transform:uppercase; color:var(--c-gold); font-weight:600; margin:0 0 10px; }
.recbox{ display:flex; flex-direction:column; }
.rrows{ display:grid; grid-template-columns:minmax(0,1fr) minmax(0,1fr); gap:16px; }
.rc-hd{ display:flex; align-items:center; gap:7px; font-family:var(--f-disp); font-weight:700; font-size:12.5px; margin-bottom:9px; }
.rrow{ display:grid; grid-template-columns:minmax(0,1fr) auto auto; gap:9px; align-items:center; width:100%; text-align:left;
  padding:7px 10px; border-radius:8px; background:var(--c-bg2); border:1px solid var(--c-line); margin-bottom:6px; cursor:pointer; transition:background .15s,border-color .15s; }
.rrow:hover{ background:var(--c-surf2); border-color:var(--c-line2); }
.rrow.feat{ border-color:var(--c-gold-d); background:linear-gradient(90deg,rgba(232,184,75,.08),var(--c-bg2) 60%); }
.reccoin{ display:flex; align-items:center; gap:6px; font-family:var(--f-disp); font-weight:600; font-size:12.5px; min-width:0; overflow:hidden; white-space:nowrap; }
.recchg{ font-family:var(--f-mono); font-size:12px; text-align:right; min-width:48px; }
.rec-empty{ font-size:11.5px; color:var(--c-mut2); padding:8px 10px; }
/* 策略前三名(彙總上線前空狀態)*/
.stratrank .mai-dot.gold{ background:var(--c-gold); box-shadow:0 0 8px var(--c-gold); }
.cmp-empty{ padding:18px; text-align:center; color:var(--c-mut); font-size:12.5px; border:1px dashed var(--c-line2); border-radius:var(--r-md); margin:8px 0 4px; }
/* 策略前三名比較榜(對應 mock cmprow)*/
.cmp-cols, .cmprow{ display:grid; grid-template-columns:minmax(140px,1.1fr) minmax(0,2fr) 64px 50px 46px; gap:12px; align-items:center; }
.cmp-cols{ padding:6px 12px 8px; font-family:var(--f-disp); font-size:9.5px; letter-spacing:1px; text-transform:uppercase; color:var(--c-mut2); }
.cmp-cols .r{ text-align:right; }
.cmprow{ width:100%; text-align:left; padding:9px 12px; border-radius:9px; border:1px solid var(--c-line); background:var(--c-bg2); margin-bottom:6px; cursor:pointer; transition:background .15s, border-color .15s; }
.cmprow:hover{ background:var(--c-surf2); border-color:var(--c-gold-d); }
.snm{ display:flex; align-items:center; gap:8px; font-family:var(--f-disp); font-weight:600; font-size:13.5px; white-space:nowrap; min-width:0; overflow:hidden; }
.snm .lock{ font-size:10px; font-style:normal; opacity:.75; }
.cmprow.locked{ opacity:.9; }
.snm .tier{ font-size:9px; font-weight:700; border-radius:5px; padding:1px 6px; font-family:var(--f-mono); letter-spacing:.5px; font-style:normal; }
.tier.member{ background:var(--c-steel-bg); color:var(--c-steel); }
.tier.vip{ background:var(--c-gold-soft); color:var(--c-gold-b); }
.tier.admin{ background:var(--c-dn-bg); color:var(--c-dn); }
.bararea{ position:relative; height:20px; }
.bararea .track{ position:absolute; left:0; right:0; top:6px; height:8px; border-radius:5px; background:var(--c-surf2); }
.bararea .fill{ position:absolute; left:0; top:3px; height:14px; border-radius:5px; background:linear-gradient(90deg,rgba(55,214,138,.45),var(--c-up)); box-shadow:0 0 12px -2px rgba(55,214,138,.5); }
.bararea .fill.neg{ background:linear-gradient(90deg,rgba(255,92,108,.45),var(--c-dn)); box-shadow:0 0 12px -2px rgba(255,92,108,.5); }
.cmprow .r{ text-align:right; font-family:var(--f-mono); font-size:12.5px; color:var(--c-mut); }
.cmprow .r.cmp-pnl{ font-weight:700; }
@media (max-width:1024px){ .topgrid{ grid-template-columns:1fr; } }
@media (max-width:768px){
  .rrows{ grid-template-columns:1fr; }
  .cmp-cols, .cmprow{ grid-template-columns:minmax(92px,1.2fr) minmax(0,1fr) 46px 38px 30px; gap:8px; }
  .snm .tier{ padding:1px 4px; }
}
</style>

<!-- ============ optimize:幣種明細免費牆(非會員/VIP 的解鎖面板,取代裸 403)============ -->
<style>
.lockwall{ display:flex; flex-direction:column; }
.lw-top{ display:flex; align-items:center; gap:10px; margin:2px 0 14px; }
.lw-coin{ font-family:var(--f-disp); font-weight:700; font-size:22px; letter-spacing:.5px; }
.lw-tag{ font-family:var(--f-mono); font-size:11px; color:var(--c-gold-b); background:var(--c-gold-soft); border:1px solid var(--c-gold-d); border-radius:6px; padding:2px 8px; margin-left:auto; }
/* 免費可見的 teaser:方向 + 評分 */
.lw-dir{ font-family:var(--f-disp); font-weight:700; font-size:13px; padding:2px 9px; border-radius:6px; background:var(--c-surf2); border:1px solid var(--c-line); color:var(--c-mut); }
.lw-dir.long{ color:var(--c-up); border-color:rgba(55,214,138,.4); }
.lw-dir.short{ color:var(--c-dn); border-color:rgba(255,92,108,.4); }
.lw-teaser{ display:flex; gap:10px; margin-bottom:14px; }
.lw-t{ flex:1; display:flex; flex-direction:column; gap:5px; background:var(--c-bg2); border:1px solid var(--c-line); border-radius:var(--r-md); padding:10px 12px; }
.lw-t-k{ font-size:11px; color:var(--c-mut); }
.lw-t-v{ font-family:var(--f-disp); font-weight:700; font-size:16px; color:var(--c-txt); }
.lw-t-v.long{ color:var(--c-up); } .lw-t-v.short{ color:var(--c-dn); }
.lw-dots{ display:flex; align-items:center; }
.lw-body{ position:relative; }
/* 被鎖區塊的示意骨架 —— 模糊處理,不含任何真實數值 */
.lw-fog{ display:flex; flex-direction:column; gap:15px; padding:20px; min-height:260px; background:var(--c-bg2); border:1px solid var(--c-line); border-radius:var(--r-lg); filter:blur(3px); opacity:.45; pointer-events:none; user-select:none; }
.lw-line{ display:flex; gap:10px; }
.lw-line i{ height:13px; border-radius:4px; background:linear-gradient(90deg,var(--c-line2),var(--c-surf2)); }
.lw-line i:nth-child(1){ flex:2; } .lw-line i:nth-child(2){ flex:3; } .lw-line i:nth-child(3){ flex:1.2; }
/* 解鎖面板 —— 疊在模糊骨架之上、置中 */
.lw-panel{ position:absolute; inset:0; display:flex; flex-direction:column; align-items:center; justify-content:center; text-align:center; gap:10px; padding:20px;
  background:radial-gradient(120% 80% at 50% 45%, rgba(10,11,15,.78), rgba(10,11,15,.55)); border-radius:var(--r-lg); }
.lw-lock{ font-size:30px; filter:drop-shadow(0 0 12px rgba(232,184,75,.5)); }
.lw-title{ font-family:var(--f-disp); font-weight:700; font-size:14px; color:var(--c-txt); }
.lw-sub{ font-size:12.5px; color:var(--c-mut); }
.lw-cta{ margin-top:6px; padding:9px 22px; border:none; border-radius:10px; cursor:pointer;
  background:linear-gradient(135deg,var(--c-gold-b),var(--c-gold-d)); color:#161206; font-family:var(--f-disp); font-weight:700; font-size:13.5px; letter-spacing:.5px;
  box-shadow:0 0 18px -4px rgba(232,184,75,.5); }
.lw-cta:hover{ filter:brightness(1.08); }
.lw-note{ margin-top:4px; font-size:10.5px; color:var(--c-mut2); max-width:280px; line-height:1.6; }
</style>

<!-- ============ optimize:個人中心頁(依 account.html mock)============ -->
<style>
.account{ max-width:1080px; }
.acc-head{ display:flex; align-items:baseline; gap:11px; margin-bottom:16px; }
.acc-head h1{ font-family:var(--f-disp); font-weight:700; font-size:20px; margin:0; }
.acc-head .sub{ color:var(--c-mut); font-size:12.5px; }
/* 個人資料摘要 */
.psum{ display:flex; align-items:center; gap:16px; background:linear-gradient(150deg,rgba(232,184,75,.08),var(--c-surf) 55%); border:1px solid var(--c-gold-d); border-radius:16px; padding:18px 20px; margin-bottom:16px; }
.psum .bigav{ width:56px; height:56px; border-radius:16px; background:linear-gradient(135deg,var(--c-gold-b),var(--c-gold-d)); display:grid; place-items:center; color:#161206; font-family:var(--f-disp); font-weight:700; font-size:24px; box-shadow:0 0 20px rgba(232,184,75,.4); flex-shrink:0; }
.psum .nm{ font-family:var(--f-disp); font-weight:700; font-size:20px; display:flex; align-items:center; gap:10px; flex-wrap:wrap; }
.acc-badge{ font-family:var(--f-disp); font-size:10px; letter-spacing:2px; color:#161206; background:linear-gradient(135deg,var(--c-gold-b),var(--c-gold)); border-radius:6px; padding:2px 9px; }
.acc-meta{ font-size:12px; color:var(--c-mut); font-family:var(--f-mono); margin-top:3px; }
.acc-quick{ margin-left:auto; display:flex; gap:8px; }
.qbtn{ font-size:12.5px; color:var(--c-mut); background:var(--c-bg2); border:1px solid var(--c-line); border-radius:9px; padding:7px 13px; cursor:pointer; }
.qbtn:hover{ color:var(--c-txt); border-color:var(--c-line2); }
.qbtn.danger{ color:var(--c-dn); border-color:rgba(255,92,108,.3); }
/* 子分頁 */
.subtabs{ display:flex; gap:4px; border-bottom:1px solid var(--c-line); margin-bottom:18px; flex-wrap:wrap; }
.subtab{ font-family:var(--f-disp); font-weight:600; font-size:14px; color:var(--c-mut); padding:10px 16px; border:none; border-bottom:2px solid transparent; margin-bottom:-1px; background:none; cursor:pointer; }
.subtab:hover{ color:var(--c-txt); }
.subtab.on{ color:var(--c-gold-b); border-bottom-color:var(--c-gold); }
.acc-rulerow{ display:flex; justify-content:flex-end; margin-bottom:12px; }
.rulebtn{ font-size:12.5px; color:var(--c-gold-b); background:var(--c-gold-soft); border:1px solid var(--c-gold-d); border-radius:9px; padding:8px 14px; font-weight:600; cursor:pointer; }
.rulebtn:hover{ background:rgba(232,184,75,.16); }
/* 推薦碼 */
.codebox{ display:flex; align-items:center; gap:14px; background:var(--c-bg2); border:1px dashed var(--c-gold-d); border-radius:12px; padding:16px 18px; flex-wrap:wrap; }
.cb-lb{ font-size:12px; color:var(--c-mut); }
.cb-code{ font-family:var(--f-mono); font-weight:600; font-size:26px; letter-spacing:3px; color:var(--c-gold-b); }
.cb-cp{ margin-left:auto; background:linear-gradient(135deg,var(--c-gold-b),var(--c-gold)); color:#161206; font-weight:700; border:none; border-radius:10px; padding:9px 16px; font-size:13px; cursor:pointer; }
.acc-refstats{ display:grid; grid-template-columns:repeat(3,1fr); gap:12px; margin-top:14px; }
.acc-refstats .rstat{ background:var(--c-bg2); border:1px solid var(--c-line); border-radius:12px; padding:14px 16px; }
.acc-refstats .k{ font-size:11.5px; color:var(--c-mut); margin-bottom:6px; }
.acc-refstats .v{ font-family:var(--f-mono); font-weight:700; font-size:24px; }
.acc-refstats .v.ok{ color:var(--c-up); }
.rewardbar{ display:flex; align-items:center; gap:14px; margin-top:14px; padding:14px 16px; border-radius:12px; background:linear-gradient(150deg,rgba(232,184,75,.09),var(--c-bg2) 60%); border:1px solid var(--c-gold-d); flex-wrap:wrap; }
.rb-t{ font-family:var(--f-disp); font-weight:700; font-size:14px; }
.rb-d{ font-size:12px; color:var(--c-mut); margin-top:3px; }
.rb-btns{ margin-left:auto; display:flex; gap:8px; flex-wrap:wrap; }
.acc-apply{ background:linear-gradient(135deg,var(--c-gold-b),var(--c-gold)); color:#161206; font-family:var(--f-disp); font-weight:700; border:none; border-radius:10px; padding:10px 18px; font-size:13.5px; white-space:nowrap; cursor:pointer; }
.acc-apply.merch{ background:var(--c-gold-soft); color:var(--c-gold-b); border:1px solid var(--c-gold-d); }
.acc-apply:disabled{ opacity:.5; cursor:not-allowed; }
.acc-apply.done{ background:var(--c-up-bg); color:var(--c-up); border:1px solid rgba(55,214,138,.4); font-weight:700; padding:10px 18px; border-radius:10px; cursor:default; }
.acc-apply.on{ box-shadow:0 0 18px -4px rgba(232,184,75,.5); }
/* 表格 */
.acc-tbl{ width:100%; border-collapse:collapse; font-size:13px; margin-top:2px; }
.acc-tbl th{ font-family:var(--f-disp); font-weight:600; font-size:10px; letter-spacing:1px; color:var(--c-mut); text-align:left; padding:9px 12px; border-bottom:1px solid var(--c-line2); text-transform:uppercase; }
.acc-tbl td{ padding:11px 12px; border-bottom:1px solid var(--c-line); }
.acc-tbl th.r, .acc-tbl td.r{ text-align:right; }
.acc-tbl td.mut{ color:var(--c-mut); }
.acc-tag{ font-size:11px; font-weight:600; border-radius:6px; padding:2px 9px; font-family:var(--f-mono); }
.acc-tag.ok{ background:var(--c-up-bg); color:var(--c-up); }
.acc-tag.pend{ background:var(--c-surf2); color:var(--c-mut); }
/* 會員資格 */
.vipcard{ display:flex; align-items:center; gap:18px; flex-wrap:wrap; }
.vip-ring{ width:70px; height:70px; border-radius:50%; border:3px solid var(--c-gold); display:grid; place-items:center; font-family:var(--f-disp); font-weight:700; font-size:20px; color:var(--c-gold-b); box-shadow:0 0 22px -4px rgba(232,184,75,.5); flex-shrink:0; }
.vip-ring.plain{ border-color:var(--c-line2); color:var(--c-mut); box-shadow:none; font-size:15px; }
.vip-t{ font-family:var(--f-disp); font-weight:700; font-size:18px; }
.vip-d{ font-size:12.5px; color:var(--c-mut); margin-top:3px; }
.vipcard .acc-apply{ margin-left:auto; font-size:15px; padding:12px 22px; border-radius:12px; }
.acc-rules{ margin:6px 0 0; padding-left:0; list-style:none; }
.acc-rules li{ font-size:13px; color:var(--c-mut); margin:7px 0; line-height:1.6; }
.acc-rules li b{ color:var(--c-txt); }
/* 帳戶設定 */
.srow{ display:flex; align-items:center; gap:14px; padding:14px 0; border-bottom:1px solid var(--c-line); }
.srow:last-child{ border-bottom:0; }
.srow .si{ width:36px; height:36px; border-radius:10px; background:var(--c-bg2); border:1px solid var(--c-line); display:grid; place-items:center; font-size:16px; flex-shrink:0; }
.srow .st{ font-weight:600; font-size:14px; }
.srow .st small{ display:block; color:var(--c-mut); font-size:11.5px; font-weight:400; }
.srow .ac{ margin-left:auto; }
.acc-sbtn{ font-size:13px; color:var(--c-txt); background:var(--c-bg2); border:1px solid var(--c-line2); border-radius:9px; padding:8px 15px; cursor:pointer; }
.acc-sbtn:hover{ border-color:var(--c-gold-d); }
.acc-sbtn.done{ color:var(--c-up); border-color:rgba(55,214,138,.4); cursor:default; }
.acc-sbtn.danger{ color:var(--c-dn); border-color:rgba(255,92,108,.35); }
/* 推播項目自選 */
.pushnote{ font-size:12px; color:var(--c-mut); margin:-2px 0 12px; line-height:1.5; }
.pushgrp{ margin-top:10px; }
.pushgrp-t{ font-size:11px; letter-spacing:1px; color:var(--c-gold); font-weight:600; margin-bottom:8px; }
.pushtogs{ display:flex; flex-wrap:wrap; gap:8px; }
.pushtog{ display:inline-flex; align-items:center; gap:6px; font-size:13px; color:var(--c-mut); background:var(--c-bg2); border:1px solid var(--c-line2); border-radius:9px; padding:7px 12px; cursor:pointer; user-select:none; transition:border-color .12s,color .12s; }
.pushtog.on{ color:var(--c-txt); border-color:var(--c-gold-d); }
.pushtog input{ accent-color:var(--c-gold); cursor:pointer; margin:0; }
@media (max-width:768px){
  .acc-refstats{ grid-template-columns:1fr; }
  .acc-quick{ margin-left:0; width:100%; }
  .rb-btns{ margin-left:0; }
  .vipcard .acc-apply{ margin-left:0; width:100%; text-align:center; }
}
</style>

<!-- ============ optimize:幣種明細 modal(依 coin.html mock,置中)============ -->
<style>
.coinmodal{ position:relative; background:var(--c-surf); border:1px solid var(--c-line2); border-radius:18px; max-width:560px; width:100%; max-height:90vh; overflow-y:auto; box-shadow:0 30px 70px -24px rgba(0,0,0,.8); }
.cm-x{ position:absolute; top:14px; right:16px; width:30px; height:30px; border-radius:9px; background:var(--c-bg2); border:1px solid var(--c-line); color:var(--c-mut); font-size:14px; cursor:pointer; z-index:2; }
.cm-x:hover{ color:var(--c-txt); }
.cm-head{ display:flex; align-items:center; gap:12px; padding:18px 20px 14px; border-bottom:1px solid var(--c-line); position:sticky; top:0; background:var(--c-surf); z-index:1; }
.cm-sym{ width:44px; height:44px; border-radius:12px; background:linear-gradient(135deg,var(--c-surf2),var(--c-bg2)); border:1px solid var(--c-line2); display:grid; place-items:center; font-family:var(--f-disp); font-weight:700; font-size:16px; color:var(--c-gold-b); flex-shrink:0; }
.cm-title .cm-s{ font-family:var(--f-disp); font-weight:700; font-size:19px; display:flex; align-items:center; gap:8px; }
.cm-title .cm-n{ font-size:11.5px; color:var(--c-mut); }
.cm-price{ margin-left:auto; text-align:right; padding-right:34px; }
.cm-price .p{ font-family:var(--f-mono); font-weight:600; font-size:18px; }
.cm-price .c{ font-family:var(--f-mono); font-size:12px; }
.cm-body{ padding:16px 20px 20px; }
.cm-dir{ display:flex; align-items:center; gap:10px; background:var(--c-up-bg); border:1px solid rgba(55,214,138,.35); border-radius:11px; padding:10px 14px; margin-bottom:16px; }
.cm-dir.short{ background:var(--c-dn-bg); border-color:rgba(255,92,108,.35); }
.cm-dir.neutral{ background:var(--c-surf2); border-color:var(--c-line); }
.cm-dir .dl{ font-family:var(--f-disp); font-weight:700; font-size:14px; color:var(--c-up); }
.cm-dir.short .dl{ color:var(--c-dn); } .cm-dir.neutral .dl{ color:var(--c-mut); }
.cm-bars{ display:flex; gap:3px; margin-left:auto; }
.cm-bars i{ width:6px; height:16px; border-radius:2px; background:var(--c-line2); }
.cm-bars i.on.long{ background:var(--c-up); } .cm-bars i.on.short{ background:var(--c-dn); } .cm-bars i.on.neutral{ background:var(--c-mut); }
.cm-grid{ display:grid; grid-template-columns:150px 1fr; gap:16px; align-items:center; margin-bottom:16px; }
.cm-scorebig{ text-align:center; background:var(--c-bg2); border:1px solid var(--c-line); border-radius:14px; padding:14px; }
.cm-scorebig .v{ font-family:var(--f-mono); font-weight:700; font-size:40px; line-height:1; color:var(--c-gold-b); }
.cm-scorebig .v small{ font-size:16px; color:var(--c-mut); }
.cm-scorebig .k{ font-size:11px; color:var(--c-mut); margin-top:4px; }
.cm-comp{ display:flex; flex-direction:column; gap:8px; }
.cm-crow{ display:flex; align-items:center; justify-content:space-between; font-size:12.5px; }
.cm-crow .cl{ color:var(--c-mut); }
.cm-cscore{ font-family:var(--f-mono); font-weight:600; }
.cm-cscore.long{ color:var(--c-up); } .cm-cscore.short{ color:var(--c-dn); } .cm-cscore.muted, .cm-cscore.neutral{ color:var(--c-mut2); }
.cm-kv{ display:grid; grid-template-columns:1fr 1fr; gap:0 16px; margin-bottom:16px; }
.cm-kv .row{ display:flex; justify-content:space-between; padding:7px 0; border-bottom:1px solid var(--c-line); font-size:12.5px; color:var(--c-mut); }
.cm-kv .row b{ font-family:var(--f-mono); color:var(--c-txt); }
.cm-rationale{ display:flex; flex-direction:column; gap:8px; margin-bottom:16px; }
.cm-rrow{ display:grid; grid-template-columns:auto auto 1fr; gap:8px; align-items:center; font-size:12.5px; }
.cm-rrow .rl-label{ font-family:var(--f-disp); font-weight:600; color:var(--c-txt); white-space:nowrap; }
.cm-rrow .rl-text{ color:var(--c-mut); }
.cm-rrow .tag{ font-size:10px; font-family:var(--f-mono); border-radius:5px; padding:1px 6px; }
.cm-rrow .tag.long{ background:var(--c-up-bg); color:var(--c-up); } .cm-rrow .tag.short{ background:var(--c-dn-bg); color:var(--c-dn); } .cm-rrow .tag.neutral{ background:var(--c-surf2); color:var(--c-mut); }
/* 進場參考:VIP 導引 / 非 VIP 鎖定 */
.cm-entry-open{ font-size:12.5px; color:var(--c-mut); background:var(--c-bg2); border:1px solid var(--c-line); border-radius:11px; padding:12px 14px; margin-bottom:12px; }
.cm-entry-open b{ color:var(--c-gold-b); }
.plock{ position:relative; border:1px solid var(--c-gold-d); border-radius:11px; overflow:hidden; background:var(--c-bg2); margin-bottom:12px; }
.plock-blur{ filter:blur(6px); opacity:.75; padding:14px; display:flex; justify-content:space-between; font-family:var(--f-mono); font-size:13px; user-select:none; }
.plock-lay{ position:absolute; inset:0; display:flex; align-items:center; justify-content:center; background:linear-gradient(90deg,rgba(10,11,15,.3),rgba(10,11,15,.6)); }
.cm-note{ font-size:11px; color:var(--c-mut2); margin:12px 0 0; }
@media (max-width:768px){
  .cm-grid{ grid-template-columns:1fr; }
  .cm-kv{ grid-template-columns:1fr; }
  .cm-rrow{ grid-template-columns:auto 1fr; }
  .cm-rrow .tag{ grid-column:2; justify-self:start; }
}
</style>

<!-- ============ optimize:方向 pill token 化 + 觀察(neutral)樣式 ============ -->
<style>
.dir{ font-family:var(--f-mono); font-weight:600; }
.dir.long{ background:var(--c-up-bg); color:var(--c-up); }
.dir.short{ background:var(--c-dn-bg); color:var(--c-dn); }
.dir.neutral{ background:var(--c-surf2); color:var(--c-mut); }
</style>

<!-- ============ optimize:頂欄 userchip 清爽 pill(名字→個人中心 + 登出)============ -->
<style>
.topbar .userchip{ display:flex; align-items:center; gap:8px; }
.topbar .userchip .namebtn{ display:flex; align-items:center; gap:8px; background:var(--c-surf); border:1px solid var(--c-line); border-radius:10px; padding:5px 11px 5px 6px; cursor:pointer; line-height:1; }
.topbar .userchip .namebtn:hover{ border-color:var(--c-gold-d); }
.uc-av{ width:24px; height:24px; border-radius:7px; background:linear-gradient(135deg,var(--c-gold-b),var(--c-gold-d)); color:#161206; font-family:var(--f-disp); font-weight:700; font-size:12px; display:grid; place-items:center; flex-shrink:0; }
.uc-name{ font-family:var(--f-disp); font-weight:600; font-size:13px; color:var(--c-txt); }
.uc-role{ font-family:var(--f-mono); font-size:9px; letter-spacing:1px; text-transform:uppercase; color:var(--c-gold-b); background:var(--c-gold-soft); border-radius:4px; padding:1px 5px; font-style:normal; }
.topbar .userchip .uc-out{ font-size:12px; }
</style>

<!-- ============ optimize:進行中止盈欄(inline 策略頁,達成變綠)============ -->
<style>
.tp-cell{ font-family:var(--f-mono); color:var(--c-mut); }
.tp-cell.hit{ color:var(--c-up); background:var(--c-up-bg); font-weight:600; }
.tppct{ display:block; font-size:10px; font-weight:400; color:var(--c-mut2); line-height:1.3; }
.tp-cell.hit .tppct{ color:var(--c-up); opacity:.75; }
</style>

<!-- ============ optimize:策略頁精簡標頭(VIP徽章 + #標籤)============ -->
<style>
.shead-row{ display:flex; align-items:center; gap:8px; flex-wrap:wrap; margin:-4px 0 14px; }
.shead-badge{ font-family:var(--f-disp); font-weight:700; font-size:10px; letter-spacing:1px; color:#161206; background:linear-gradient(135deg,var(--c-gold-b),var(--c-gold)); border-radius:6px; padding:3px 9px; }
.stag2{ font-family:var(--f-mono); font-size:11px; color:var(--c-mut); background:var(--c-bg2); border:1px solid var(--c-line); border-radius:6px; padding:2px 8px; }
</style>

<!-- ============ optimize:表格容器可橫向捲動(桌機寬表不撐破頁面)============ -->
<style>
.tblwrap{ overflow-x:auto; -webkit-overflow-scrolling:touch; max-width:100%; }
</style>

<!-- ============ optimize:市場熱力圖(比例式 treemap · 面積=成交量/依漲跌上色 · 玻璃質感 + 動畫)============ -->
<style>
.mkt-tree { position:relative; width:100%; aspect-ratio:100/62; margin-top:4px; border-radius:12px; overflow:hidden;
  background:radial-gradient(120% 140% at 50% 0%, #14161d, #0a0b0f 70%); box-shadow:inset 0 0 40px rgba(0,0,0,.5); }
.heat-tile { position:absolute; container-type:size; display:flex; flex-direction:column; align-items:center; justify-content:center; gap:1px;
  border:1.5px solid var(--c-bg); border-radius:8px; cursor:pointer; color:#fff; text-align:center; overflow:hidden; box-sizing:border-box; padding:2px;
  background-blend-mode:overlay, normal; transition:transform .22s cubic-bezier(.2,.85,.3,1), filter .2s, box-shadow .22s;
  animation:tilein .55s cubic-bezier(.34,1.35,.5,1) backwards; animation-delay:calc(var(--i) * 18ms); will-change:transform; }
/* 玻璃高光:左上受光、底部暗角,增加立體感 */
.heat-tile::before { content:""; position:absolute; inset:0; pointer-events:none; border-radius:inherit;
  background:linear-gradient(155deg, rgba(255,255,255,.22), rgba(255,255,255,0) 42%), radial-gradient(120% 90% at 50% 120%, rgba(0,0,0,.35), transparent 70%); }
/* hover:放大抬升 + 自身顏色光暈 + 斜向反光掃過 */
.heat-tile:hover { transform:scale(1.06) translateZ(0); filter:brightness(1.25) saturate(1.15); z-index:20;
  box-shadow:0 10px 30px rgba(0,0,0,.55), 0 0 22px 2px rgba(var(--glow),.6); border-color:rgba(255,255,255,.8); }
.heat-tile::after { content:""; position:absolute; top:0; left:-120%; width:60%; height:100%; pointer-events:none;
  background:linear-gradient(105deg, transparent, rgba(255,255,255,.38), transparent); transform:skewX(-18deg); transition:none; }
.heat-tile:hover::after { animation:heatshine .6s ease-out; }
.heat-tile.hot { animation:tilein .55s cubic-bezier(.34,1.35,.5,1) backwards, heatpulse 1.8s ease-in-out calc(var(--i)*18ms + .55s) infinite; z-index:3; }
/* 字級隨磚塊自身大小自動縮放(容器查詢單位),塞不下才 ellipsis —— 不再硬切長幣名 */
.ht-coin { position:relative; max-width:96%; font-family:var(--f-disp); font-weight:800; line-height:1.04; letter-spacing:.2px;
  text-shadow:0 1px 3px rgba(0,0,0,.6); white-space:nowrap; overflow:hidden; text-overflow:ellipsis; font-size:clamp(7px, min(20cqw, 34cqh), 28px); }
.ht-chg { position:relative; max-width:96%; font-family:var(--f-mono); text-shadow:0 1px 3px rgba(0,0,0,.6); white-space:nowrap; overflow:hidden;
  display:inline-flex; align-items:center; gap:2px; font-size:clamp(6px, min(13cqw, 24cqh), 14px); }
.ht-arw { font-style:normal; font-size:.85em; animation:arwbob 1.1s ease-in-out infinite; }
.heat-tile.hot.up .ht-arw { color:#d6ffe9; } .heat-tile.hot:not(.up) .ht-arw { color:#ffdfe3; }
.heat-tile.sm .ht-chg { display:none; }
.heat-tile.tiny .ht-coin, .heat-tile.tiny .ht-chg { display:none; }
@keyframes tilein { 0% { opacity:0; transform:scale(.4); } 100% { opacity:1; transform:scale(1); } }
@keyframes heatshine { from { left:-120%; } to { left:130%; } }
@keyframes arwbob { 0%,100% { transform:translateY(0); } 50% { transform:translateY(-2px); } }
@keyframes heatpulse { 0%,100% { box-shadow:0 0 0 0 rgba(var(--glow),0), inset 0 0 0 0 rgba(var(--glow),0); }
  50% { box-shadow:0 0 18px 2px rgba(var(--glow),.9), inset 0 0 10px rgba(var(--glow),.35); } }
@media (max-width:768px){ .mkt-tree { aspect-ratio:100/108; } }
@media (prefers-reduced-motion:reduce){ .heat-tile, .heat-tile.hot, .ht-arw { animation:none; } .heat-tile:hover::after { animation:none; } }
</style>

<!-- ============ optimize:VIP 策略免費牆 teaser(會員可見進行中持倉:幣種/入場價/方向)============ -->
<style>
.strat-teaser .stt-tier{ margin-left:8px; font-size:10px; font-weight:700; border-radius:5px; padding:2px 7px; font-family:var(--f-mono); letter-spacing:.5px; }
.stt-banner{ display:flex; align-items:center; gap:14px; flex-wrap:wrap; background:linear-gradient(120deg, var(--c-gold-soft), rgba(232,184,75,.04));
  border:1px solid var(--c-gold-d); border-radius:var(--r-lg); padding:14px 16px; margin-bottom:14px; }
.stt-lock{ font-size:24px; flex:0 0 auto; }
.stt-btxt{ flex:1 1 320px; font-size:12.5px; color:var(--c-txt); line-height:1.6; }
.stt-btxt b{ color:var(--c-gold-b); }
.stt-cta{ flex:0 0 auto; background:var(--c-gold); color:#1a1408; border:none; border-radius:9px; padding:10px 16px;
  font-family:var(--f-disp); font-weight:800; font-size:13px; cursor:pointer; box-shadow:0 4px 14px rgba(232,184,75,.3); transition:filter .15s, transform .15s; }
.stt-cta:hover{ filter:brightness(1.08); transform:translateY(-1px); }
.stt-table .stt-blur{ filter:blur(5px); opacity:.7; user-select:none; font-family:var(--f-mono); }
.stt-table .stt-blur-h{ opacity:.5; }
.stt-table tbody tr, .stt-table tbody tr{ pointer-events:none; }
</style>

<!-- ============ optimize:後台 admin 版型重構(黑金 · 重排 layout,非沿用舊版)============ -->
<style>
/* ---- 子分頁 pill:金色分頁 ---- */
.adminnav{ gap:8px; margin:14px 0 18px; }
.adminnav button{ background:var(--c-bg2); border:1px solid var(--c-line2); color:var(--c-mut); border-radius:10px; padding:8px 16px; font-size:13px; font-weight:600; transition:all .14s; }
.adminnav button:hover{ color:var(--c-txt); border-color:var(--c-gold-d); }
.adminnav button.on{ background:var(--c-gold-soft); border-color:var(--c-gold); color:var(--c-gold-b); font-weight:700; box-shadow:0 0 0 1px rgba(232,184,75,.18); }
.admin-msg{ background:var(--c-surf); border:1px solid var(--c-line); border-left:3px solid var(--c-gold); border-radius:var(--r-md); color:var(--c-txt); padding:10px 14px; }

/* ---- 面板卡:統一內距 + 邊到邊卡頭(金色左標)---- */
.card.adminbox{ background:var(--c-surf); border:1px solid var(--c-line); border-radius:var(--r-lg); padding:16px 18px 18px; margin-bottom:16px; }
.adminbox > .psub{ margin:-16px -18px 16px; padding:14px 18px; border-bottom:1px solid var(--c-line); font-family:var(--f-disp); font-weight:700; font-size:15px; display:flex; align-items:center; gap:10px; }
.adminbox > .psub::before{ content:""; width:3px; height:15px; border-radius:2px; background:var(--c-gold); flex:0 0 auto; }
.adminbox > .psub .minibtn{ margin-left:auto; }
.adminbox > h4.cfg-sub{ margin:20px -18px 12px; padding:14px 18px 0; border-top:1px solid var(--c-line); font-family:var(--f-disp); font-weight:700; font-size:13.5px; color:var(--c-gold-b); display:flex; align-items:center; gap:10px; }

/* ---- 設定列:label 固定寬 + 細分隔線,像設定清單 ---- */
.cfg-row{ display:flex; align-items:center; gap:12px; margin:0; padding:12px 2px; border-bottom:1px solid var(--c-line); flex-wrap:wrap; }
.cfg-row:last-of-type{ border-bottom:0; }
.cfg-k{ width:120px; min-width:120px; color:var(--c-mut); font-size:12.5px; }
.authin{ background:var(--c-bg2); border:1px solid var(--c-line2); border-radius:var(--r-md); color:var(--c-txt); padding:8px 11px; font-size:13px; }
.authin:focus{ outline:none; border-color:var(--c-gold); }
.cfg-social{ display:flex; align-items:center; gap:8px; padding:9px 0; border-bottom:1px solid var(--c-line); }
.cfg-social select{ background:var(--c-bg2); border:1px solid var(--c-line2); color:var(--c-txt); border-radius:8px; padding:7px 9px; font-size:12.5px; }
.ae-addrow{ display:flex; gap:10px; margin-top:16px; }
.cfg-logo, .cfg-qr{ border:1px solid var(--c-line2); border-radius:8px; background:var(--c-bg2); padding:3px; }

/* ---- 標籤權限:設定清單列 ---- */
.tabperms{ display:flex; flex-direction:column; }
.tabperm-row{ display:flex; align-items:center; gap:12px; padding:11px 2px; border-bottom:1px solid var(--c-line); flex-wrap:wrap; }
.tabperm-row:last-child{ border-bottom:0; }
.tabperm-name{ width:130px; min-width:130px; font-family:var(--f-disp); font-weight:600; font-size:13px; color:var(--c-txt); }
.tabperm-opts{ display:flex; align-items:center; gap:5px; flex-wrap:wrap; }
.tabperm-sep{ color:var(--c-mut2); margin:0 3px; }

/* ---- 策略設定:單排手風琴清單(預設全折疊,要調的才展開)---- */
.strat-list{ display:flex; flex-direction:column; gap:8px; margin:6px 0 2px; }
.strat-item{ background:var(--c-bg2); border:1px solid var(--c-line); border-radius:var(--r-md); overflow:hidden; transition:border-color .14s; }
.strat-item.open{ border-color:var(--c-gold-d); }
.strat-head{ display:flex; align-items:center; gap:11px; padding:11px 14px; cursor:pointer; user-select:none; transition:background .12s; }
.strat-head:hover{ background:var(--c-surf); }
.strat-caret{ color:var(--c-mut2); font-size:11px; width:11px; flex:0 0 auto; transition:transform .16s, color .16s; }
.strat-item.open .strat-caret{ transform:rotate(90deg); color:var(--c-gold); }
.strat-name{ font-family:var(--f-disp); font-weight:700; font-size:14.5px; color:var(--c-txt); flex:0 0 auto; }
.strat-headsum{ flex:1; min-width:0; color:var(--c-mut2); font-size:11.5px; white-space:nowrap; overflow:hidden; text-overflow:ellipsis; }
.strat-status{ font-size:11px; font-weight:700; flex:0 0 auto; }
.strat-status.long{ color:var(--c-up); } .strat-status.short{ color:var(--c-mut2); }
.strat-body{ border-top:1px solid var(--c-line); background:var(--c-surf); padding:2px 0; }
.stratcfg-line{ padding:9px 16px; margin:0; border-bottom:1px solid rgba(255,255,255,.035); align-items:center; }
.stratcfg-line:last-child{ border-bottom:0; }
.stratcfg-foot{ border-top:1px solid var(--c-line); margin-top:2px; padding-top:12px; }
.stratcfg-foot .minibtn{ margin-left:6px; }
.stratcfg-foot .minibtn:first-of-type{ margin-left:auto; }
.stratcfg-k{ min-width:66px; color:var(--c-mut); font-size:11.5px; }
.stratcfg-num{ background:var(--c-bg2); border:1px solid var(--c-line2); color:var(--c-txt); border-radius:7px; }
.stratcfg-num:focus{ outline:none; border-color:var(--c-gold); }
.stratcfg-hint{ color:var(--c-mut2); }
.stratcfg-hint.warn{ color:var(--c-gold-b); }
.stratcfg-chk{ color:var(--c-txt); }

/* ---- 選取狀態一律金色(原藍)---- */
.roleopt{ background:var(--c-bg2); border:1px solid var(--c-line2); color:var(--c-mut); border-radius:7px; padding:4px 10px; transition:all .12s; }
.roleopt:hover{ color:var(--c-txt); border-color:var(--c-gold-d); }
.roleopt.on{ background:var(--c-gold-soft); border-color:var(--c-gold); color:var(--c-gold-b); font-weight:700; }
.roleopt.dim{ opacity:.45; cursor:not-allowed; }
.tagchip{ background:var(--c-bg2); border:1px solid var(--c-line2); color:var(--c-mut); transition:all .12s; }
.tagchip:hover{ color:var(--c-txt); border-color:var(--c-gold-d); }
.tagchip.on{ background:var(--c-gold-soft); border-color:var(--c-gold); color:var(--c-gold-b); font-weight:600; }
.toggle{ background:var(--c-line2); } .toggle.on{ background:var(--c-up); }

/* ---- 按鈕 ---- */
.minibtn{ background:var(--c-bg2); border:1px solid var(--c-line2); color:var(--c-txt); border-radius:7px; transition:all .12s; }
.minibtn:hover{ border-color:var(--c-gold-d); }
.minibtn.del, .minibtn.warn{ color:var(--c-dn); border-color:rgba(255,92,108,.4); }
.loginbtn{ background:var(--c-gold); border:1px solid var(--c-gold); color:#1a1408; font-weight:800; border-radius:9px; padding:9px 16px; transition:filter .14s; }
.loginbtn:hover{ filter:brightness(1.07); }
.regbtn{ border-radius:9px; }
.okbtn{ background:var(--c-up-bg); color:var(--c-up); border:1px solid rgba(55,214,138,.4); }
.nobtn, .delbtn{ background:var(--c-dn-bg); color:var(--c-dn); border:1px solid rgba(255,92,108,.4); }
.delbtn:hover{ background:rgba(255,92,108,.18); }

/* ---- 頁尾說明改為 note 卡 ---- */
.loginhint{ color:var(--c-mut2); font-size:11.5px; line-height:1.75; background:var(--c-bg2); border:1px solid var(--c-line); border-radius:var(--r-md); padding:12px 14px; margin-top:16px; }
.loginhint b{ color:var(--c-mut); }

/* ---- 審核卡(VIP 申請 / 用戶註冊待審核)token 化 ---- */
.reviewcard{ background:var(--c-bg2); border:1px solid var(--c-line); border-radius:var(--r-md); padding:12px; }
.reviewproof, .vipproof{ background:var(--c-bg); border:1px solid var(--c-line2); }
.reviewproof.empty{ color:var(--c-mut2); }
.vplabel{ background:rgba(0,0,0,.62); color:var(--c-txt); }
.vpnone{ color:var(--c-mut2); }
</style>

<!-- ============ optimize:手機資訊表格壓縮到不用左右滑(font/padding 縮 + 隱藏次要欄)============ -->
<style>
@media (max-width:640px){
  /* 關鍵:蓋掉舊的 display:block(那會讓表格縮成內容寬、靠左、右邊空一塊)。
     改回 display:table + width:100% → 欄位自動撐滿分配;內容太寬則以換行避免溢出。 */
  .grid{ display:table; width:100%; table-layout:auto; overflow:visible; white-space:normal; font-size:11px; }
  .grid th{ white-space:nowrap; }
  .grid td{ padding:6px 6px; }
  .grid th{ padding:6px 6px; font-size:10.5px; }
  .grid .coin{ font-size:11.5px; }
  .grid .chip{ padding:1px 5px; font-size:10px; }
  .grid td.vol, .grid .tsmall{ font-size:10px; }
  .grid th.rank, .grid td.rank{ width:22px; padding-left:2px; padding-right:2px; }
  /* 7 欄的寬表(OI 儀表板 / 多空推薦):手機隱藏次要的「品質」欄,其餘就塞得下 */
  .oi-sortable th:nth-child(4), .oi-sortable td:nth-child(4){ display:none; }        /* OI:品質 */
  .signals-grid th:nth-child(5), .signals-grid td:nth-child(5){ display:none; }       /* 多空推薦:品質 */
  /* 策略表(進行中/已結束,包在 .tblwrap):欄位多,改回「橫向捲動」而非壓縮換行 ——
     以自然內容寬度呈現、結果標籤等單行不折;窄於容器時仍撐滿。資訊表(裸 .grid)維持撐滿。 */
  .tblwrap .grid{ width:auto; min-width:100%; white-space:nowrap; }
  .otag{ white-space:nowrap; display:inline-block; }
}
</style>
