<template>
  <div class="page home">
    <!-- 页头：唯一 h1 + 状态/账号/时长 + 唯一主操作 -->
    <PageHeader :title="t('home.title')">
      <template #meta>
        <span class="state" :class="state.online ? 'on' : 'off'">
          <span class="state-dot" aria-hidden="true"></span>
          {{ state.online ? t('home.status.connected') : t('home.status.disconnected') }}
        </span>
        <span class="meta-item" :class="{ unset: !hasAccount }" :title="accountText">
          <i class="fas fa-user" aria-hidden="true"></i>{{ accountText }}
        </span>
        <span v-if="(state.online || state.sysOnline) && state.uptimeSeconds >= 0" class="meta-item">
          <i class="far fa-clock" aria-hidden="true"></i>{{ t('home.uptime') }} {{ formatDuration(state.uptimeSeconds) }}
        </span>
      </template>
      <template #actions>
        <button class="btn connect-btn" :class="state.online ? 'btn-danger' : 'btn-primary'"
                :disabled="state.dialBusy" @click="onDialToggle">
          <i :class="state.online ? 'fas fa-power-off' : 'fas fa-plug'" aria-hidden="true"></i>
          {{ dialButtonText }}
        </button>
      </template>
    </PageHeader>

    <!-- 流量统计图：Clash Verge 同款 Canvas 折线图（平滑贝塞尔 + 渐变填充 + 悬停十字线） -->
    <SectionCard :title="t('home.chart.title')" icon="fas fa-chart-line">
      <template #actions>
        <!-- 视图控件放在卡片头：叠在绘图区里会压住曲线，也让空态更干净 -->
        <button class="cv-control" type="button" :title="t('home.chart.rangeTip')" @click="cycleRange">
          {{ tf('home.chart.rangeMinutes', timeRange) }}
        </button>
        <button class="cv-control" type="button" :title="t('home.chart.styleTip')"
                :aria-pressed="chartStyle === 'bezier'" @click="toggleStyle">
          <i :class="chartStyle === 'bezier' ? 'fas fa-wave-square' : 'fas fa-chart-line'"
             aria-hidden="true"></i>
          {{ chartStyle === 'bezier' ? t('home.chart.styleSmooth') : t('home.chart.styleLinear') }}
        </button>
        <span v-if="!state.prefs.sniffing" class="hint-chip paused">
          <i class="fas fa-pause" aria-hidden="true"></i>{{ t('home.chart.paused') }}
        </span>
        <!-- 链路质量：近 1 分钟窗口的时延/抖动/丢包 -->
        <span v-if="qualityChip" class="hint-chip quality" :class="qualityTone" :title="t('home.quality.tip')">
          <i class="fas fa-heartbeat" aria-hidden="true"></i>{{ qualityChip }}
        </span>
      </template>

      <div ref="chartWrap" class="chart-wrap" @mousemove="onGraphMove" @mouseleave="onGraphLeave">
        <canvas ref="canvasRef" class="chart-canvas"></canvas>
        <canvas v-if="tooltip.visible" ref="hoverCanvasRef" class="chart-canvas chart-hover"></canvas>

        <!-- 无数据时给出明确空态，而不是留一块空白的绘图区 -->
        <EmptyState v-if="!displayData.length" class="chart-empty" size="sm"
                    icon="far fa-chart-bar" :title="t('home.chart.empty')"/>

        <!-- 图例：色点表达系列，文字用中性色——文字若与曲线同色，
             线正好穿过标签时会变成「蓝底蓝字」 -->
        <div v-if="displayData.length" class="cv-legend">
          <span class="lg-up"><i aria-hidden="true"></i>{{ t('home.chart.up') }}</span>
          <span class="lg-down"><i aria-hidden="true"></i>{{ t('home.chart.down') }}</span>
        </div>

        <!-- 悬停数值提示 -->
        <div v-if="tooltip.visible" class="cv-tooltip" :style="tooltipStyle">
          <div class="cv-tt-time">{{ tooltip.time }}</div>
          <div class="cv-tt-up">↑ {{ tooltip.upSpeed }}</div>
          <div class="cv-tt-down">↓ {{ tooltip.downSpeed }}</div>
        </div>
      </div>
    </SectionCard>

    <!-- 本次嗅探会话统计 -->
    <div class="stat-grid">
      <div v-for="c in statCards" :key="c.key" class="card stat-card">
        <MetricCard :label="c.label" :value="c.value" :unit="c.unit"
                    :context="c.sub" :tone="c.tone" :idle="c.idle"/>
      </div>
    </div>

    <!-- 网站测速 + IP 信息：Clash Verge 首页同款卡片 -->
    <div class="duo-grid">
      <!-- 网站测速：不自动测；左键点瓦片单测，右键编辑/删除；+ 弹窗新增（Clash 同款自建测试点） -->
      <SectionCard class="duo-card" :title="t('home.speed.title')" icon="fas fa-tachometer-alt">
        <template #actions>
          <button class="duo-refresh" :title="t('home.speed.addTitle')" :aria-label="t('home.speed.addTitle')"
                  @click="openAdd">
            <i class="fas fa-plus" aria-hidden="true"></i>
          </button>
          <button class="duo-refresh" :disabled="latBusy || !siteList.length" :title="t('home.speed.refresh')"
                  :aria-label="t('home.speed.refresh')" @click="testAllSites">
            <i class="fas fa-sync-alt" :class="{ spinning: latBusy }" aria-hidden="true"></i>
          </button>
        </template>

        <div v-if="siteList.length" class="lat-grid">
          <button v-for="(s, i) in siteList" :key="s.url + i" class="lat-item" :title="s.url"
                  :aria-label="tileLabel(s)"
                  :disabled="testingMap[s.url]" @click="testOneSite(s)" @contextmenu.prevent="openCtx(i, $event)">
            <span class="lat-avatar" :style="{ background: siteColor(s) }">
              <img v-if="resolveIcon(s)" class="lat-icon" :src="resolveIcon(s)" alt="">
              <template v-else>{{ siteMark(s) }}</template>
            </span>
            <span class="lat-name">{{ siteName(s) }}</span>
            <span class="lat-ms" :class="latencyClass(s)">
              <i v-if="testingMap[s.url]" class="fas fa-circle-notch fa-spin" aria-hidden="true"></i>
              <template v-else-if="isUntested(s)">
                <!-- 待测态只留占位符；「测试」提示在 hover / 键盘聚焦时才出现，
                     避免六个瓦片同时重复同一条按钮文案 -->
                <span class="lat-idle" aria-hidden="true">--</span>
                <span class="lat-hint">{{ t('home.speed.test') }}</span>
              </template>
              <template v-else>{{ latencyText(s) }}</template>
            </span>
          </button>
        </div>
        <div v-else class="lat-empty">{{ t('home.speed.empty') }}</div>
      </SectionCard>

      <!-- IP 信息：公网出口归属 + 本机内网地址，点 IP 值复制 -->
      <SectionCard class="duo-card" :title="t('home.ip.title')" icon="fas fa-globe-asia">
        <template #actions>
          <span class="ip-badge" :class="{ proxied: ipProxied }" :title="t('home.ip.egressTip')">
            <i :class="ipProxied ? 'fas fa-shield-alt' : 'fas fa-network-wired'" aria-hidden="true"></i>
            {{ ipEgressLabel }}
          </span>
          <button class="duo-refresh" :disabled="ipBusy" :title="t('home.ip.refresh')"
                  :aria-label="t('home.ip.refresh')" @click="refreshIpInfo(true)">
            <i class="fas fa-sync-alt" :class="{ spinning: ipBusy }" aria-hidden="true"></i>
          </button>
        </template>
        <div class="ip-body">
          <div class="ip-row">
            <span class="ip-label">{{ t('home.ip.public') }}</span>
            <span class="ip-value mono" :title="t('home.ip.copyHint')" @click="copyText(ipInfo.ip)">
              {{ ipInfo.ip || t('home.ip.unset') }}
            </span>
          </div>
          <div class="ip-row">
            <span class="ip-label">{{ t('home.ip.location') }}</span>
            <span class="ip-value">{{ ipLocation }}</span>
          </div>
          <div class="ip-row">
            <span class="ip-label">{{ t('home.ip.isp') }}</span>
            <span class="ip-value wrap">{{ ispText }}</span>
          </div>
          <div class="ip-row">
            <span class="ip-label">{{ t('home.ip.asn') }}</span>
            <span class="ip-value wrap">{{ asText }}</span>
          </div>
          <div class="ip-row">
            <span class="ip-label">{{ t('home.ip.timezone') }}</span>
            <span class="ip-value">{{ timezoneText }}</span>
          </div>
          <div class="ip-row">
            <span class="ip-label">{{ t('home.ip.local') }}</span>
            <span class="ip-value mono" :title="t('home.ip.copyHint')" @click="copyText(ipInfo.localIp)">
              {{ ipInfo.localIp || t('home.ip.unset') }}
            </span>
          </div>
        </div>
      </SectionCard>
    </div>

    <!-- 测试点右键菜单：编辑 / 删除（内置站点同样可操作） -->
    <div v-if="ctx.visible" class="ctx-mask" @click="ctx.visible = false" @contextmenu.prevent="ctx.visible = false">
      <div class="ctx-menu" :style="{ left: ctx.x + 'px', top: ctx.y + 'px' }" @click.stop>
        <button class="ctx-item" @click="startEdit">
          <i class="fas fa-pen"></i>{{ t('home.speed.edit') }}
        </button>
        <button class="ctx-item ctx-danger" @click="removeSite">
          <i class="fas fa-trash-alt"></i>{{ t('home.speed.delete') }}
        </button>
      </div>
    </div>

    <!-- 新增/编辑测试点弹窗：灰色蒙版，点蒙版关闭；浮动标签表单 -->
    <div v-if="modal.open" class="modal-mask" @click="modal.open = false">
      <div class="modal-card" @click.stop>
        <div class="modal-title">
          {{ modal.editIndex >= 0 ? t('home.speed.editTitle') : t('home.speed.addTitle') }}
        </div>
        <div class="ff">
          <input ref="nameInput" v-model.trim="modal.draft.name" placeholder=" " spellcheck="false"
                 @keyup.enter="saveModal">
          <label>{{ t('home.speed.fName') }}</label>
        </div>
        <div class="ff has-preview">
          <span class="ff-preview" :style="modalPreviewStyle">
            <img v-if="modalIconPreview" :src="modalIconPreview" alt="">
            <template v-else>{{ modalMark }}</template>
          </span>
          <input v-model.trim="modal.draft.icon" placeholder=" " spellcheck="false">
          <label>{{ t('home.speed.fIcon') }}</label>
        </div>
        <div class="ff">
          <input v-model.trim="modal.draft.url" placeholder=" " spellcheck="false" @keyup.enter="saveModal">
          <label>{{ t('home.speed.fUrl') }}</label>
        </div>
        <div class="modal-btns">
          <button class="btn" @click="modal.open = false">{{ t('home.speed.cancel') }}</button>
          <button class="btn btn-primary" @click="saveModal">{{ t('home.speed.save') }}</button>
        </div>
      </div>
    </div>
  </div>
</template>

<script setup>
import { computed, nextTick, onBeforeUnmount, onMounted, reactive, ref, watch } from 'vue'
import { state, doDial, doDisconnect, formatSpeed, formatBytes, formatDuration, showToast, patchSettings } from '../store'
import { api, on, EV } from '../bridge'
import { t, tf } from '../i18n'
import PageHeader from './ui/PageHeader.vue'
import SectionCard from './ui/SectionCard.vue'
import MetricCard from './ui/MetricCard.vue'
import EmptyState from './ui/EmptyState.vue'
import iconBilibili from '../assets/sites/bilibili.svg'
import iconBaidu from '../assets/sites/baidu.svg'
import iconGithub from '../assets/sites/github.svg'
import iconBing from '../assets/sites/bing.svg'
import iconDouYin from '../assets/sites/douyin.svg'
import iconGoogle from '../assets/sites/google.svg'

// ------------------------------------------------------------ 宽带账号与拨号 ----

// 只读展示当前宽带账号；未设置时提示去「宽带」页配置
const hasAccount = computed(() => !!(state.broadband?.username || '').trim())
const accountText = computed(() => {
  const name = (state.broadband?.username || '').trim()
  return name || t('home.account.unset')
})

const dialButtonText = computed(() => {
  if (state.dialBusy) return state.dialLabel || t('home.dial.dialing')
  return state.online ? t('home.dial.disconnect') : t('home.dial.connect')
})

function onDialToggle() {
  if (state.dialBusy) return
  if (state.online) doDisconnect()
  else doDial()
}

// ------------------------------------------------------ 流量图（Clash Verge 同款） ----
// 1:1 移植 Clash Verge Rev 的 EnhancedCanvasTrafficGraph：
// 常量、Y 轴动态标定（min/max + 10% 余量）、中点二次贝塞尔、渐变面积填充、
// 时间轴自适应标注、悬停虚线十字线与数值浮层、显式按钮切换平滑/直线、
// 时间范围 1/5/10 分钟循环、DPR 缩放、失焦/数据过期暂停重绘。
const MAX_POINTS = 300
const LINE_WIDTH_UP = 2.5
const LINE_WIDTH_DOWN = 2.5
const LINE_WIDTH_GRID = 0.5
const ALPHA_GRADIENT = 0.15
const ALPHA_LINE = 0.9
const PADDING_TOP = 16
const PADDING_RIGHT = 16
const PADDING_BOTTOM = 32
const PADDING_LEFT = 35
const STALE_DATA_THRESHOLD = 2500 // 超时无新数据 => 暂停重绘，保持最后一帧

const chartWrap = ref(null)
const canvasRef = ref(null)
const hoverCanvasRef = ref(null)

const timeRange = ref(10) // 1 | 5 | 10（分钟）
const chartStyle = ref('bezier') // bezier | line
const tooltip = reactive({
  visible: false,
  x: 0,
  y: 0,
  upSpeed: '',
  downSpeed: '',
  time: '',
  dataIndex: -1,
  highlightY: 0,
})

// 主题色从 CSS 变量解析（CV 用 MUI palette，随主题变化；本应用同理）
const colors = reactive({ up: '', down: '', grid: '', text: '', bg: '' })
const COLOR_VARS = {
  up: '--c-chart-up',
  down: '--c-chart-down',
  grid: '--c-chart-grid',
  text: '--c-chart-axis',
  bg: '--c-card',
}
function resolveColors() {
  const cs = getComputedStyle(document.documentElement)
  for (const [key, v] of Object.entries(COLOR_VARS)) {
    colors[key] = cs.getPropertyValue(v).trim()
  }
}

// 展示数据：按时间范围截取 + 超出 300 点时均匀抽稀（保留首尾点）
const displayData = computed(() => {
  const cutoff = Date.now() - timeRange.value * 60 * 1000
  const src = state.samples.filter((s) => s.t >= cutoff)
  if (src.length <= MAX_POINTS) return src
  const step = (src.length - 1) / (MAX_POINTS - 1)
  const out = []
  for (let i = 0; i < MAX_POINTS; i++) out.push(src[Math.round(i * step)])
  return out
})

// Y 轴动态标定：极值外加 10% 余量，贴地曲线更好看
function computeYScale(data) {
  if (data.length === 0) return { topValue: 1024, bottomValue: 0 }
  let maxValue = 0
  let minValue = Infinity
  for (const p of data) {
    if (p.up > maxValue) maxValue = p.up
    if (p.down > maxValue) maxValue = p.down
    if (p.up < minValue) minValue = p.up
    if (p.down < minValue) minValue = p.down
  }
  if (!isFinite(minValue)) minValue = 0
  if (maxValue === 0) return { topValue: 1024, bottomValue: 0 }
  const range = maxValue - minValue
  if (range === 0) return { topValue: maxValue * 1.2, bottomValue: 0 }
  return {
    topValue: maxValue + range * 0.1,
    bottomValue: Math.max(0, minValue - range * 0.1),
  }
}
const yScale = computed(() => computeYScale(displayData.value))

function calculateY(value, height, topValue, bottomValue) {
  const topY = PADDING_TOP + 10
  const bottomY = height - PADDING_BOTTOM - 5
  if (topValue === bottomValue) return bottomY
  const ratio = (value - bottomValue) / (topValue - bottomValue)
  return bottomY - ratio * (bottomY - topY)
}

/** 流量格式化（与 CV parse-traffic 一致）：3 位有效数字 + 二进制单位。 */
const UNITS = ['B', 'KB', 'MB', 'GB', 'TB', 'PB', 'EB', 'ZB', 'YB']
function parseTraffic(num) {
  if (typeof num !== 'number') return ['NaN', '']
  const exp = num < 1 ? 0 : Math.min(Math.floor(Math.log2(num) / 10), UNITS.length - 1)
  const dat = num / Math.pow(1024, exp)
  const ret = Math.round(dat) >= 1000 ? dat.toFixed(0) : dat.toPrecision(3)
  return [ret, UNITS[exp]]
}

const pad2 = (n) => String(n).padStart(2, '0')
const fmtHourMinute = (ts) => {
  const d = new Date(ts)
  return `${pad2(d.getHours())}:${pad2(d.getMinutes())}`
}
const fmtMinuteSecond = (ts) => {
  const d = new Date(ts)
  return `${pad2(d.getMinutes())}:${pad2(d.getSeconds())}`
}
const fmtHourMinuteSecond = (ts) => {
  const d = new Date(ts)
  return `${pad2(d.getHours())}:${pad2(d.getMinutes())}:${pad2(d.getSeconds())}`
}

// ------------------------------------------------------------ Canvas 绘制 ----

function syncCanvasSize(canvas) {
  const ctx = canvas.getContext('2d')
  if (!ctx) return null
  const rect = canvas.getBoundingClientRect()
  const dpr = window.devicePixelRatio || 1
  const pixelWidth = Math.max(1, Math.floor(rect.width * dpr))
  const pixelHeight = Math.max(1, Math.floor(rect.height * dpr))
  if (canvas.width !== pixelWidth || canvas.height !== pixelHeight) {
    canvas.width = pixelWidth
    canvas.height = pixelHeight
    ctx.setTransform(1, 0, 0, 1, 0, 0)
    ctx.scale(dpr, dpr)
  }
  return { ctx, cssWidth: rect.width, cssHeight: rect.height }
}

function clearCanvas(canvas) {
  if (!canvas) return
  const synced = syncCanvasSize(canvas)
  if (!synced) return
  synced.ctx.clearRect(0, 0, synced.cssWidth, synced.cssHeight)
}

/** Y 轴：底/中/顶 3 个刻度，底顶画横线，非 0 标签垫底色块盖住网格。 */
function drawYAxis(ctx, width, height, topValue, bottomValue) {
  const topY = PADDING_TOP + 10
  const bottomY = height - PADDING_BOTTOM - 5
  const middleY = (topY + bottomY) / 2
  const middleValue = (bottomValue + topValue) / 2

  const formatTrafficValue = (bytes) => {
    if (bytes === 0) return '0'
    if (bytes < 1024) return `${Math.round(bytes)}B`
    if (bytes < 1024 * 1024) return `${Math.round(bytes / 1024)}KB`
    return `${(bytes / (1024 * 1024)).toFixed(1)}MB`
  }

  const ticks = [
    { label: formatTrafficValue(bottomValue), y: bottomY },
    { label: formatTrafficValue(middleValue), y: middleY },
    { label: formatTrafficValue(topValue), y: topY },
  ]

  ctx.save()
  ticks.forEach((tick, index) => {
    const isBottomTick = index === 0
    const isTopTick = index === ticks.length - 1
    if (isBottomTick || isTopTick) {
      ctx.strokeStyle = colors.grid
      ctx.lineWidth = isBottomTick ? 0.8 : 0.4
      ctx.globalAlpha = isBottomTick ? 0.25 : 0.15
      ctx.beginPath()
      ctx.moveTo(PADDING_LEFT, tick.y)
      ctx.lineTo(width - PADDING_RIGHT, tick.y)
      ctx.stroke()
    }
    ctx.fillStyle = colors.text;
    ctx.font = "10px -apple-system, BlinkMacSystemFont, 'Segoe UI', Arial, sans-serif"
    ctx.globalAlpha = 0.9
    ctx.textAlign = 'right'
    ctx.textBaseline = 'middle'
    if (tick.label !== '0') {
      const labelWidth = ctx.measureText(tick.label).width
      ctx.globalAlpha = 0.15
      ctx.fillStyle = colors.bg
      ctx.fillRect(PADDING_LEFT - labelWidth - 8, tick.y - 6, labelWidth + 4, 12)
    }
    ctx.globalAlpha = 0.9
    ctx.fillStyle = colors.text
    ctx.fillText(tick.label, PADDING_LEFT - 4, tick.y)
  })
  ctx.restore()
}

/** 网格：横向 4 条 + 纵向 6 条。 */
function drawGrid(ctx, width, height) {
  const effectiveWidth = width - PADDING_LEFT - PADDING_RIGHT
  const effectiveHeight = height - PADDING_TOP - PADDING_BOTTOM

  ctx.save()
  ctx.strokeStyle = colors.grid
  ctx.lineWidth = LINE_WIDTH_GRID
  ctx.globalAlpha = 0.7

  const horizontalLines = 4
  for (let i = 1; i <= horizontalLines; i++) {
    const y = PADDING_TOP + (effectiveHeight / (horizontalLines + 1)) * i
    ctx.beginPath()
    ctx.moveTo(PADDING_LEFT, y)
    ctx.lineTo(width - PADDING_RIGHT, y)
    ctx.stroke()
  }
  const verticalLines = 6
  for (let i = 1; i <= verticalLines; i++) {
    const x = PADDING_LEFT + (effectiveWidth / (verticalLines + 1)) * i
    ctx.beginPath()
    ctx.moveTo(x, PADDING_TOP)
    ctx.lineTo(x, height - PADDING_BOTTOM)
    ctx.stroke()
  }
  ctx.restore()
}

/** 时间轴标注策略：范围越短标签越密、精度越高。 */
function getTimeDisplayStrategy(minutes) {
  switch (minutes) {
    case 1:
      return { maxLabels: 6, formatTime: fmtMinuteSecond, minPixelDistance: 35 }
    case 5:
      return { maxLabels: 6, formatTime: fmtHourMinute, minPixelDistance: 38 }
    default:
      return { maxLabels: 8, formatTime: fmtHourMinute, minPixelDistance: 40 }
  }
}

function drawTimeAxis(ctx, width, height, data) {
  if (data.length === 0) return
  const effectiveWidth = width - PADDING_LEFT - PADDING_RIGHT
  const timeAxisY = height - PADDING_BOTTOM + 14
  // 样本跨度不足 3 分钟时改用「时:分:秒」：否则 1/5/10 分钟档位下
  // 轴上会连续出现多个相同的 "18:42"，读起来像渲染错误。
  const spanMs = data.length > 1 ? data[data.length - 1].t - data[0].t : 0
  const strategy = spanMs > 0 && spanMs < 3 * 60 * 1000
    ? { maxLabels: 6, formatTime: fmtHourMinuteSecond, minPixelDistance: 58 }
    : getTimeDisplayStrategy(timeRange.value)

  ctx.save()
  ctx.fillStyle = colors.text
  ctx.font = "11px -apple-system, BlinkMacSystemFont, 'Segoe UI', Arial, sans-serif"
  ctx.globalAlpha = 0.8

  const targetLabels = Math.min(strategy.maxLabels, data.length)
  const step = Math.max(1, Math.floor(data.length / (targetLabels - 1)))
  const minPixelDistance = strategy.minPixelDistance || 45
  const actualStep = Math.max(step, Math.ceil((data.length * minPixelDistance) / effectiveWidth))

  const timePoints = []
  if (data[0].t) {
    timePoints.push({ x: PADDING_LEFT, label: strategy.formatTime(data[0].t) })
  }
  for (let i = actualStep; i < data.length - actualStep; i += actualStep) {
    const x = PADDING_LEFT + (i / (data.length - 1)) * effectiveWidth
    timePoints.push({ x, label: strategy.formatTime(data[i].t) })
  }
  if (data.length > 1 && data[data.length - 1].t) {
    const lastX = width - PADDING_RIGHT
    const lastPoint = timePoints[timePoints.length - 1]
    if (!lastPoint || lastX - lastPoint.x >= minPixelDistance) {
      timePoints.push({ x: lastX, label: strategy.formatTime(data[data.length - 1].t) })
    }
  }

  // 相邻标签重复时只画第一个：抽稀后仍可能取到同一秒/同一分钟
  let lastLabel = ''
  timePoints.forEach((point, index) => {
    if (point.label === lastLabel) return
    lastLabel = point.label
    if (index === 0) {
      ctx.textAlign = 'left'
    } else if (index === timePoints.length - 1) {
      ctx.textAlign = 'right'
    } else {
      ctx.textAlign = 'center'
    }
    ctx.fillText(point.label, point.x, timeAxisY)
  })
  ctx.restore()
}

/** 流量曲线：贝塞尔模式下先画渐变面积，再描 2.5px 圆角线条；直线模式仅描线。 */
function drawTrafficLine(ctx, data, valueKey, width, height, color, topValue, bottomValue) {
  if (data.length < 2) return

  const effectiveWidth = width - PADDING_LEFT - PADDING_RIGHT
  const lastIndex = data.length - 1
  const getX = (index) => PADDING_LEFT + (index / lastIndex) * effectiveWidth
  const getY = (index) => calculateY(data[index][valueKey], height, topValue, bottomValue)

  ctx.save()

  if (chartStyle.value === 'bezier') {
    const gradient = ctx.createLinearGradient(0, PADDING_TOP, 0, height - PADDING_BOTTOM)
    gradient.addColorStop(
      0,
      `${color}${Math.round(ALPHA_GRADIENT * 255).toString(16).padStart(2, '0')}`,
    )
    gradient.addColorStop(1, `${color}00`)

    ctx.beginPath()
    ctx.moveTo(getX(0), getY(0))
    for (let i = 1; i < data.length; i++) {
      const currentX = getX(i)
      const currentY = getY(i)
      const nextIndex = Math.min(i + 1, lastIndex)
      const controlX = (currentX + getX(nextIndex)) / 2
      const controlY = (currentY + getY(nextIndex)) / 2
      ctx.quadraticCurveTo(currentX, currentY, controlX, controlY)
    }
    ctx.lineTo(getX(lastIndex), height - PADDING_BOTTOM)
    ctx.lineTo(getX(0), height - PADDING_BOTTOM)
    ctx.closePath()
    ctx.fillStyle = gradient
    ctx.fill()
  }

  ctx.beginPath()
  ctx.strokeStyle = color
  ctx.lineWidth = valueKey === 'up' ? LINE_WIDTH_UP : LINE_WIDTH_DOWN
  ctx.lineCap = 'round'
  ctx.lineJoin = 'round'
  ctx.globalAlpha = ALPHA_LINE

  ctx.moveTo(getX(0), getY(0))
  if (chartStyle.value === 'bezier') {
    for (let i = 1; i < data.length; i++) {
      const currentX = getX(i)
      const currentY = getY(i)
      const nextIndex = Math.min(i + 1, lastIndex)
      const controlX = (currentX + getX(nextIndex)) / 2
      const controlY = (currentY + getY(nextIndex)) / 2
      ctx.quadraticCurveTo(currentX, currentY, controlX, controlY)
    }
  } else {
    for (let i = 1; i < data.length; i++) {
      ctx.lineTo(getX(i), getY(i))
    }
  }
  ctx.stroke()
  ctx.restore()
}

function drawGraph() {
  const canvas = canvasRef.value
  if (!canvas || displayData.value.length === 0) {
    clearCanvas(canvas)
    clearCanvas(hoverCanvasRef.value)
    return
  }
  const synced = syncCanvasSize(canvas)
  if (!synced) return
  const { ctx, cssWidth, cssHeight } = synced

  ctx.clearRect(0, 0, cssWidth, cssHeight)
  const { topValue, bottomValue } = yScale.value

  drawYAxis(ctx, cssWidth, cssHeight, topValue, bottomValue)
  drawGrid(ctx, cssWidth, cssHeight)
  drawTimeAxis(ctx, cssWidth, cssHeight, displayData.value)
  drawTrafficLine(ctx, displayData.value, 'down', cssWidth, cssHeight, colors.down, topValue, bottomValue)
  drawTrafficLine(ctx, displayData.value, 'up', cssWidth, cssHeight, colors.up, topValue, bottomValue)

  clearCanvas(hoverCanvasRef.value)
}

/** 悬停层：过数据点的虚线十字线（竖线全高，横线在较大值一侧）。 */
function drawHoverOverlay() {
  const canvas = hoverCanvasRef.value
  if (!canvas || displayData.value.length < 2 || !tooltip.visible || tooltip.dataIndex < 0) {
    clearCanvas(canvas)
    return
  }
  const synced = syncCanvasSize(canvas)
  if (!synced) return
  const { ctx, cssWidth, cssHeight } = synced
  ctx.clearRect(0, 0, cssWidth, cssHeight)

  const effectiveWidth = cssWidth - PADDING_LEFT - PADDING_RIGHT
  const dataX =
    PADDING_LEFT + (tooltip.dataIndex / (displayData.value.length - 1)) * effectiveWidth

  ctx.save()
  ctx.strokeStyle = colors.text
  ctx.lineWidth = 1
  ctx.globalAlpha = 0.6
  ctx.setLineDash([4, 4])
  ctx.beginPath()
  ctx.moveTo(dataX, PADDING_TOP)
  ctx.lineTo(dataX, cssHeight - PADDING_BOTTOM)
  ctx.stroke()
  ctx.beginPath()
  ctx.moveTo(PADDING_LEFT, tooltip.highlightY)
  ctx.lineTo(cssWidth - PADDING_RIGHT, tooltip.highlightY)
  ctx.stroke()
  ctx.restore()
}

// ---- 重绘调度：rAF 节流 + 数据签名去重 + 失焦/数据过期跳过 ----

let drawFrame = null
let hoverFrame = null
let moveFrame = null
let lastSig = null
let lastDataTs = 0

function scheduleDrawGraph() {
  if (drawFrame !== null) return
  drawFrame = requestAnimationFrame(() => {
    drawFrame = null
    if (document.hidden) return

    const d = displayData.value
    if (d.length === 0) {
      lastSig = ''
      lastDataTs = 0
      drawGraph()
      return
    }
    // 数据过期（断开/暂停嗅探）时保持最后一帧，与 CV 行为一致
    const lastTs = d[d.length - 1].t
    if (lastDataTs > 0 && Date.now() - lastTs > STALE_DATA_THRESHOLD) return
    lastDataTs = lastTs

    const sig = `${d.length}:${d[0].t}:${lastTs}:${chartStyle.value}:${timeRange.value}:${colors.down}`
    if (sig === lastSig) return
    lastSig = sig

    drawGraph()
    drawHoverOverlay()
  })
}

function scheduleHoverDraw() {
  if (hoverFrame !== null) return
  hoverFrame = requestAnimationFrame(() => {
    hoverFrame = null
    drawHoverOverlay()
  })
}

watch(displayData, scheduleDrawGraph)
watch(chartStyle, () => {
  lastSig = null
  scheduleDrawGraph()
})
watch(timeRange, () => {
  lastSig = null
  scheduleDrawGraph()
})
watch(() => state.theme, () => {
  resolveColors()
  lastSig = null
  scheduleDrawGraph()
})
watch(tooltip, scheduleHoverDraw)

// ---- 交互：悬停 tooltip / 点击切样式 / 范围循环 ----

function onGraphMove(event) {
  const data = displayData.value
  if (data.length === 0) return
  const { clientX, clientY } = event
  if (moveFrame !== null) return
  moveFrame = requestAnimationFrame(() => {
    moveFrame = null
    const canvas = canvasRef.value
    if (!canvas || !displayData.value.length) return
    const rect = canvas.getBoundingClientRect()
    const mouseX = clientX - rect.left
    const mouseY = clientY - rect.top
    const effectiveWidth = rect.width - PADDING_LEFT - PADDING_RIGHT
    if (effectiveWidth <= 0) return
    const ratio = Math.max(0, Math.min(1, (mouseX - PADDING_LEFT) / effectiveWidth))
    const dataIndex = Math.round(ratio * (displayData.value.length - 1))
    if (dataIndex < 0 || dataIndex >= displayData.value.length) return
    const point = displayData.value[dataIndex]
    const [upValue, upUnit] = parseTraffic(point.up)
    const [downValue, downUnit] = parseTraffic(point.down)
    const { topValue, bottomValue } = yScale.value
    const upY = calculateY(point.up, rect.height, topValue, bottomValue)
    const downY = calculateY(point.down, rect.height, topValue, bottomValue)
    const highlightY = Math.max(point.up, point.down) === point.up ? upY : downY

    tooltip.x = mouseX
    tooltip.y = mouseY
    tooltip.upSpeed = `${upValue}${upUnit}/s`
    tooltip.downSpeed = `${downValue}${downUnit}/s`
    tooltip.time = point.t ? fmtHourMinuteSecond(point.t) : ''
    tooltip.dataIndex = dataIndex
    tooltip.highlightY = highlightY
    tooltip.visible = true
  })
}

function onGraphLeave() {
  if (moveFrame !== null) {
    cancelAnimationFrame(moveFrame)
    moveFrame = null
  }
  tooltip.visible = false
}

function toggleStyle() {
  chartStyle.value = chartStyle.value === 'bezier' ? 'line' : 'bezier'
}

function cycleRange() {
  timeRange.value = timeRange.value === 1 ? 5 : timeRange.value === 5 ? 10 : 1
}

const tooltipStyle = computed(() => ({
  left: `${tooltip.x + 8}px`,
  top: `${tooltip.y - 8}px`,
  transform: tooltip.x > 200 ? 'translateX(-100%)' : 'translateX(0)',
}))

let resizeObs = null
onMounted(() => {
  resolveColors()
  lastSig = null
  scheduleDrawGraph()
  if (typeof ResizeObserver !== 'undefined' && chartWrap.value) {
    resizeObs = new ResizeObserver(() => {
      lastSig = null
      scheduleDrawGraph()
    })
    resizeObs.observe(chartWrap.value)
  }
  // IP 信息：进入首页即查询（与 CV 首页行为一致）；网站测速不自动跑，由用户点击触发
  refreshIpInfo(true)
  startIpPoll()
  document.addEventListener('visibilitychange', onIpVisible)
  window.addEventListener('focus', onIpFocus)
  // 系统代理被外部切换（代理软件/VPN）时后端会推事件：立即刷新，不等轮询
  offSysProxy = on(EV.systemProxy, () => refreshIpInfo(true))
})
onBeforeUnmount(() => {
  if (resizeObs) resizeObs.disconnect()
  if (drawFrame !== null) cancelAnimationFrame(drawFrame)
  if (hoverFrame !== null) cancelAnimationFrame(hoverFrame)
  if (moveFrame !== null) cancelAnimationFrame(moveFrame)
  stopIpPoll()
  if (proxyRefreshTimer) clearTimeout(proxyRefreshTimer)
  document.removeEventListener('visibilitychange', onIpVisible)
  window.removeEventListener('focus', onIpFocus)
  if (offSysProxy) offSysProxy()
})

// ---------------------------------------------------- 网站测速 / IP 信息（Clash Verge 同款） ----
// 测速跟随应用内代理开关；IP 查询再逐级回退到系统代理（固定 / PAC）与直连。
// 卡片标注的是「本次查询的出口」，不是系统当前出口（TUN 类 VPN 不在代理层）。
// 浏览器 dev 走 bridge mock。
// 测速不自动触发（点刷新全测 / 点瓦片单测）；测试点全部数据化存于设置 speedSites：
// 未配置过（null）时显示内置默认站点；右键任一瓦片可编辑/删除（内置站点同样可操作）；
// 点 + 弹窗新增，图标可选。latencyMs: null 未测 | -1 失败 | >=0 毫秒；
// 配色阈值与 CV 一致（<200 绿 / <500 橙 / 其余红）。

const MAX_SITES = 12

// 内置默认测试点（icon 为本地打包的品牌 SVG）；仅作为未配置时的展示种子与
// 图标回退，任何编辑/删除/新增都会写入设置数据。
// 图标自带配色（彩色 logo），统一白底色块衬图，故这里不再需要 bg 字段。
const BUILTIN_SITES = [
  { name: 'Bilibili', url: 'https://www.bilibili.com', icon: iconBilibili },
  { name: 'Baidu', url: 'https://www.baidu.com', icon: iconBaidu },
  { name: 'GitHub', url: 'https://github.com', icon: iconGithub },
  { name: 'Bing', url: 'https://www.bing.com', icon: iconBing },
  { name: 'DouYin', url: 'https://www.douyin.com', icon: iconDouYin },
  { name: 'Google', url: 'https://www.google.com', icon: iconGoogle }
]

const latBusy = ref(false)
const ipBusy = ref(false)
const ipInfo = reactive({ ip: '', country: '', regionName: '', city: '', isp: '', as: '', timezone: '', localIp: '', viaProxy: false, egress: '' })
// 按测试点 URL 记录结果与进行中状态（latencyMs: null 未测 | -1 失败 | >=0 毫秒）
const latResults = reactive({})
const testingMap = reactive({})

// 生效测试点列表：设置里配置过（非 null）就完全以用户数据为准（可为空），
// 未配置过则展示内置默认站点。
const siteList = computed(() => {
  const custom = state.settings?.speedSites
  if (custom == null) return BUILTIN_SITES
  return Array.isArray(custom) ? custom : BUILTIN_SITES
})

function siteName(s) {
  return s.name || hostOf(s.url)
}

function siteMark(s) {
  const src = siteName(s)
  return src ? src.charAt(0).toUpperCase() : '?'
}

// 站点图标：设置了 icon 用之；否则内置站点回退打包图标；自建站点回退首字母
function resolveIcon(s) {
  if (s.icon) return s.icon
  const b = BUILTIN_SITES.find((x) => x.url === s.url)
  return b ? b.icon : ''
}

function siteColor(s) {
  // 图标自带配色的站点（内置 + 自定义 URL 图标）：白底色块衬图
  if (resolveIcon(s)) return '#fff'
  // 无图标自建点：按名字/URL 哈希取色，保证同一点颜色稳定
  let h = 0
  for (const ch of siteName(s) + s.url) h = (h * 31 + ch.charCodeAt(0)) >>> 0
  return `hsl(${h % 360}, 52%, 44%)`
}

function hostOf(url) {
  try {
    return new URL(url).hostname.replace(/^www\./, '')
  } catch (e) {
    return url
  }
}

function mergeLatency(res) {
  if (!Array.isArray(res)) return
  for (const r of res) {
    if (r && r.url) latResults[r.url] = r.latencyMs
  }
}

async function testAllSites() {
  if (latBusy.value || !siteList.value.length) return
  latBusy.value = true
  siteList.value.forEach((s) => { testingMap[s.url] = true })
  try {
    mergeLatency(await api.SiteLatencyCheck(siteList.value.map((s) => s.url)))
  } catch (e) {
    /* 后端不可达时保持原状态 */
  } finally {
    siteList.value.forEach((s) => { testingMap[s.url] = false })
    latBusy.value = false
  }
}

async function testOneSite(s) {
  if (latBusy.value || testingMap[s.url]) return
  testingMap[s.url] = true
  try {
    mergeLatency(await api.SiteLatencyCheck([s.url]))
  } catch (e) {
    /* 忽略 */
  } finally {
    testingMap[s.url] = false
  }
}

function isUntested(s) {
  const ms = latResults[s.url]
  return ms === null || ms === undefined
}

function latencyText(s) {
  const ms = latResults[s.url]
  if (isUntested(s)) return '--'
  if (ms < 0) return t('home.speed.fail')
  return `${ms} ms`
}

/** 瓦片的无障碍名称：内部文本在待测态只有「--」，读屏需要完整语义 */
function tileLabel(s) {
  const state = isUntested(s) ? t('home.speed.test') : latencyText(s)
  return `${siteName(s)}: ${state}`
}

function latencyClass(s) {
  const ms = latResults[s.url]
  if (testingMap[s.url]) return 'pending'
  if (ms === null || ms === undefined) return 'todo'
  if (ms < 0) return 'bad'
  if (ms < 200) return 'good'
  if (ms < 500) return 'mid'
  return 'bad'
}

// ---- 测试点数据：右键编辑/删除 + 弹窗新增，全部写入设置 speedSites ----

// 把展示项收敛为持久化字段（name/url/icon）
function persistSite(s) {
  return { name: s.name || '', url: s.url, icon: s.icon || '' }
}

function writeSites(list) {
  patchSettings({ speedSites: list.map(persistSite) })
}

// 右键菜单
const ctx = reactive({ visible: false, x: 0, y: 0, index: -1 })

function openCtx(i, e) {
  // 菜单约 120x84，贴近右/下边缘时向内收
  ctx.x = Math.min(e.clientX, window.innerWidth - 136)
  ctx.y = Math.min(e.clientY, window.innerHeight - 96)
  ctx.index = i
  ctx.visible = true
}

// 新增/编辑弹窗
const modal = reactive({ open: false, editIndex: -1, draft: { name: '', icon: '', url: '' } })
const nameInput = ref(null)

function openAdd() {
  if (siteList.value.length >= MAX_SITES) {
    showToast(tf('home.speed.maxSites', MAX_SITES), 'warning')
    return
  }
  modal.editIndex = -1
  modal.draft = { name: '', icon: '', url: '' }
  modal.open = true
  nextTick(() => nameInput.value?.focus())
}

function startEdit() {
  ctx.visible = false
  const s = siteList.value[ctx.index]
  if (!s) return
  // 打包图标只是内置站点的展示回退，不算数据：编辑时 icon 字段留空
  const b = BUILTIN_SITES.find((x) => x.url === s.url)
  const icon = !s.icon || (b && s.icon === b.icon) ? '' : s.icon
  modal.editIndex = ctx.index
  modal.draft = { name: s.name || '', icon, url: s.url }
  modal.open = true
  nextTick(() => nameInput.value?.focus())
}

// 删除右键选中的测试点（写入设置，内置站点同样可删）
function removeSite() {
  const i = ctx.index
  ctx.visible = false
  const next = siteList.value.map(persistSite)
  if (i < 0 || i >= next.length) return
  next.splice(i, 1)
  writeSites(next)
}

// 弹窗「图标」预览：填了图标 URL 用之，否则内置站点回退打包图标，再回退首字母
const modalIconPreview = computed(() => {
  const d = modal.draft
  if (d.icon) return d.icon
  const b = BUILTIN_SITES.find((x) => x.url === d.url)
  return b ? b.icon : ''
})

const modalMark = computed(() => (modal.draft.name || hostOf(modal.draft.url) || '?').charAt(0).toUpperCase())

// 预览框底色：图标自带配色（彩色 logo）统一白底衬图
const modalPreviewStyle = computed(() => {
  const d = modal.draft
  if (d.icon) return { background: '#fff' }
  const b = BUILTIN_SITES.find((x) => x.url === d.url)
  return b ? { background: '#fff' } : {}
})

function saveModal() {
  const url = modal.draft.url.trim()
  if (!/^https?:\/\//i.test(url)) {
    showToast(t('home.speed.badUrl'), 'error')
    return
  }
  const icon = modal.draft.icon.trim()
  if (icon && !/^https?:\/\//i.test(icon) && !/^data:image\//i.test(icon)) {
    showToast(t('home.speed.badIcon'), 'error')
    return
  }
  const next = siteList.value.map(persistSite)
  const entry = { name: modal.draft.name.trim(), url, icon }
  if (next.some((s, i) => s.url === url && i !== modal.editIndex)) {
    showToast(t('home.speed.dupUrl'), 'error')
    return
  }
  if (modal.editIndex >= 0) {
    if (modal.editIndex >= next.length) return
    next[modal.editIndex] = entry
  } else {
    if (next.length >= MAX_SITES) {
      showToast(tf('home.speed.maxSites', MAX_SITES), 'warning')
      return
    }
    next.push(entry)
  }
  writeSites(next)
  modal.open = false
}

// IP 查询节流与周期：按钮 / 切回窗口 / 代理设置变更 / 定时轮询共用同一入口，
// 避免重复请求（免费 IP 源都有额度上限，常态约 1.5 次/分钟足够）。
const IP_MIN_GAP_MS = 30 * 1000
const IP_REFRESH_MS = 90 * 1000
let lastIpAt = 0
let ipTimer = null

/**
 * 查询公网出口信息。
 * @param {boolean} force 用户明确动作（点刷新 / 改代理设置 / 刚上线）时越过节流
 */
async function refreshIpInfo(force = false) {
  if (ipBusy.value) return
  if (!force && Date.now() - lastIpAt < IP_MIN_GAP_MS) return
  ipBusy.value = true
  lastIpAt = Date.now()
  try {
    const info = await api.GetIPInfo()
    // 后端查询失败时仍会回传结构体（IP/归属为空）：保留上次结果，
    // 避免一次网络抖动（或系统代理不可用）把整张卡片清空。
    if (info && info.ip) Object.assign(ipInfo, info)
  } catch (e) {
    /* 查询失败时保留上次结果 */
  }
  ipBusy.value = false
}

// 出口标识：后端回显本次查询实际走的出口（direct / app-proxy / system-proxy），
// 旧数据回退到 viaProxy。不能把「应用代理开关」当成「系统当前出口」来展示。
const ipEgress = computed(() => ipInfo.egress || (ipInfo.viaProxy ? 'app-proxy' : 'direct'))
// 隧道虽然不是 HTTP 代理，但流量确实被接管，徽标按「已接管」展示
const ipProxied = computed(() => ipEgress.value !== 'direct')
const ipEgressLabel = computed(() => {
  switch (ipEgress.value) {
    case 'app-proxy':
      return t('home.ip.viaProxy')
    case 'system-proxy':
      return t('home.ip.viaSystem')
    case 'tunnel':
      // TUN 模式 / 系统级 VPN：HTTP 层没有代理，但默认路由被虚拟网卡接管
      return t('home.ip.viaTunnel')
    default:
      return t('home.ip.direct')
  }
})

/** 定时轮询只在窗口可见且在线时进行：离线查询必然失败，白白占用 8 秒超时。 */
function ipPollDue() {
  return document.visibilityState === 'visible' && (state.online || state.sysOnline)
}

function startIpPoll() {
  stopIpPoll()
  ipTimer = setInterval(() => {
    if (ipPollDue()) refreshIpInfo()
  }, IP_REFRESH_MS)
}

function stopIpPoll() {
  if (ipTimer) {
    clearInterval(ipTimer)
    ipTimer = null
  }
}

/** 窗口重新可见 / 重新获得焦点（典型场景：去代理软件开了 VPN 再切回来）时重查。 */
function onIpVisible() {
  if (document.visibilityState === 'visible') refreshIpInfo()
}

function onIpFocus() {
  refreshIpInfo()
}

// 应用内代理设置变化后立刻重查：出口换了，卡片必须跟着换（旧实现只改了
// 设置项，卡片会一直显示上一个出口）。用签名串比较，避免后端回推相同
// 设置时触发无谓查询。
const proxySignature = () => {
  const s = state.settings || {}
  return [s.proxyEnabled, s.proxyType, s.proxyHost, s.proxyPort, s.proxyBypass, s.proxyAuthEnabled].join('|')
}

let proxyRefreshTimer = null
// 系统代理变更事件的取消订阅句柄
let offSysProxy = null
watch(proxySignature, () => {
  // 首帧 Bootstrap 填入 settings 属于初始化，不是用户改代理：跳过，
  // 否则会在挂载查询之外再打一次（此时 settings 从 null 变为实际值）。
  if (!state.ready) return
  // 设置是「本地乐观更新 + 异步落盘」：立刻查询可能仍读到代理侧的旧配置，
  // 相当于没刷新。稍等一拍既避开这个竞态，也合并快速连续的改动。
  clearTimeout(proxyRefreshTimer)
  proxyRefreshTimer = setTimeout(() => refreshIpInfo(true), 500)
})

const ipLocation = computed(() => {
  const parts = [ipInfo.country, ipInfo.regionName, ipInfo.city].filter(Boolean)
  return parts.join(' · ') || t('home.ip.unset')
})

const ispText = computed(() => ipInfo.isp || t('home.ip.unset'))

// AS 编号单独一行：之前与运营商拼在一行又长又重复（如 "… · AS4837 CHINA UNICOM …"）
const asText = computed(() => ipInfo.as || t('home.ip.unset'))

// IANA 时区名转 UTC 偏移展示（如 Asia/Shanghai → UTC+8），失败时只显示原名
const timezoneText = computed(() => {
  if (!ipInfo.timezone) return t('home.ip.unset')
  try {
    const parts = new Intl.DateTimeFormat('en-US', { timeZone: ipInfo.timezone, timeZoneName: 'shortOffset' }).formatToParts(new Date())
    const tz = parts.find((p) => p.type === 'timeZoneName')
    const offset = tz ? tz.value.replace(/^GMT/, 'UTC') : ''
    return offset ? `${ipInfo.timezone} (${offset})` : ipInfo.timezone
  } catch (e) {
    return ipInfo.timezone
  }
})

async function copyText(text) {
  if (!text) return
  try {
    await navigator.clipboard.writeText(text)
    showToast(t('toast.copied'), 'success')
  } catch (e) {
    // WebView2 未授予剪贴板权限时退回 execCommand
    const ta = document.createElement('textarea')
    ta.value = text
    ta.style.position = 'fixed'
    ta.style.opacity = '0'
    document.body.appendChild(ta)
    ta.select()
    const ok = document.execCommand('copy')
    ta.remove()
    showToast(ok ? t('toast.copied') : t('toast.copyFail'), ok ? 'success' : 'error')
  }
}

// 有效在线由离线转在线（拨号成功/系统直连）后自动刷新 IP 信息，
// 便于拨号后直接看到新出口归属；测速按用户要求不自动触发。
watch(
  () => state.online || state.sysOnline,
  (live, was) => {
    if (live && !was) refreshIpInfo(true)
  }
)

// ------------------------------------------------------------ 链路质量 ----

// 质量 chip：离线或无样本时不显示，避免界面出现一排 0
const qualityChip = computed(() => {
  const q = state.quality || {}
  if (!(state.online || state.sysOnline)) return ''
  if (!q.source) return ''
  // PPPoE 对端常常不足 1ms，RoundTripTime 会是 0；显示成 <1 比 0ms 诚实
  const lat = q.latencyMs > 0 ? q.latencyMs : '<1'
  return tf('home.quality.chip', lat, q.jitterMs, q.lossPct)
})

// 分级只看丢包与时延两个硬指标：丢包优先，时延次之
const qualityTone = computed(() => {
  const q = state.quality || {}
  if ((q.lossPct || 0) >= 5) return 'bad'
  if ((q.latencyMs || 0) >= 150) return 'warn'
  return 'ok'
})

// ------------------------------------------------------------ 状态卡片 ----

/** "12.3 MB/s" → ["12.3", "MB/s"]：数值按大号字显示，单位降一档 */
function splitMetric(text) {
  const i = text.lastIndexOf(' ')
  return i > 0 ? [text.slice(0, i), text.slice(i + 1)] : [text, '']
}

const statCards = computed(() => {
  // 有效在线（本应用拨号 ∨ 系统直连）即视为实时
  const live = (state.online || state.sysOnline) && state.prefs.sniffing
  const peakOf = (v) => `${t('home.card.peak')} ${v > 0 ? formatSpeed(v) : '--'}`
  const build = (key, label, text, sub, tone) => {
    const [value, unit] = splitMetric(live ? text : '--')
    return { key, label, value, unit, sub, tone, idle: !live }
  }
  return [
    build('upSpeed', t('home.card.upSpeed'), formatSpeed(state.upSpeed), peakOf(state.peakUp), 'up'),
    build('downSpeed', t('home.card.downSpeed'), formatSpeed(state.downSpeed), peakOf(state.peakDown), 'down'),
    // 累计流量与速率分开配色：上下行颜色只用于与图表对应的实时速率
    build('upTraffic', t('home.card.upTraffic'),
      state.sessionUp > 0 ? formatBytes(state.sessionUp) : '--',
      t('home.card.session'), 'default'),
    build('downTraffic', t('home.card.downTraffic'),
      state.sessionDown > 0 ? formatBytes(state.sessionDown) : '--',
      t('home.card.session'), 'default')
  ]
})
</script>

<style scoped>
.home {
  display: flex;
  flex-direction: column;
  gap: var(--space-4);
  padding: var(--space-4) var(--space-5);
  height: 100%;
  min-height: 0;
  /* 新增两张卡片后内容更高：最小窗口高度下纵向滚动兜底，避免底部卡片被裁切 */
  overflow-y: auto;
  overflow-x: hidden;
}

/* 状态与账号：文本 + 图标，不再只靠一个 9px 圆点的颜色表达状态 */
.state {
  display: inline-flex;
  align-items: center;
  gap: 6px;
  height: 22px;
  padding: 0 9px;
  border-radius: var(--radius-pill);
  font-size: var(--text-xs);
  font-weight: var(--weight-medium);
  white-space: nowrap;
}

.state.on {
  color: var(--c-status-online);
  background: color-mix(in srgb, var(--c-status-online) 12%, transparent);
}

.state.off {
  color: var(--text-muted);
  background: var(--surface-muted);
}

.state-dot {
  width: 6px;
  height: 6px;
  border-radius: 50%;
  flex: 0 0 auto;
  background: currentColor;
}

.meta-item {
  display: inline-flex;
  align-items: center;
  gap: 6px;
  min-width: 0;
  max-width: 300px;
  font-size: var(--text-xs);
  color: var(--text-secondary);
  white-space: nowrap;
  overflow: hidden;
  text-overflow: ellipsis;
}

.meta-item i {
  font-size: var(--text-xs);
  color: var(--text-muted);
}

.meta-item.unset {
  color: var(--text-muted);
}

.connect-btn {
  min-width: 118px;
  height: var(--control-height-lg);
  font-weight: var(--weight-heading);
}

/* 卡片头右侧的状态 chip（暂停 / 链路质量） */
.hint-chip {
  display: inline-flex;
  align-items: center;
  gap: 4px;
  font-size: var(--text-xs);
  color: var(--text-muted);
  white-space: nowrap;
}

.hint-chip.paused {
  color: var(--c-warning);
}

/* 链路质量 chip：颜色分级只用文字色，不抢流量图的视觉重心 */
.hint-chip.quality {
  display: inline-flex;
  align-items: center;
  gap: 4px;
}

.hint-chip.quality.ok {
  color: var(--c-success);
}

.hint-chip.quality.warn {
  color: var(--c-warning);
}

.hint-chip.quality.bad {
  color: var(--danger);
}

/* 图表区：CV 的绘图盒子（圆角 + 悬停底色），高度固定 130px。
   整块不再可点：样式与时间范围都有显式按钮，避免误触改掉曲线样式。 */
.chart-wrap {
  flex: 0 0 auto;
  height: 130px;
  position: relative;
  overflow: hidden;
  border-radius: var(--radius-control);
  background: var(--surface-muted);
}

/* 空态覆盖绘图区，居中显示 */
.chart-empty {
  position: absolute;
  inset: 0;
  z-index: 1;
}

.chart-canvas {
  position: absolute;
  inset: 0;
  width: 100%;
  height: 100%;
  display: block;
}

.chart-hover {
  pointer-events: none;
}

/* 卡片头里的视图控件：时间范围与曲线样式 */
.cv-control {
  display: inline-flex;
  align-items: center;
  gap: 4px;
  font-family: inherit;
  font-size: var(--text-xs);
  font-weight: var(--weight-medium);
  color: var(--text-secondary);
  background: var(--surface);
  border: 1px solid var(--border-default);
  border-radius: var(--radius-control);
  height: 22px;
  padding: 0 8px;
  cursor: pointer;
  user-select: none;
  white-space: nowrap;
}

.cv-control:hover {
  color: var(--accent);
  border-color: var(--accent);
}

.cv-control i {
  font-size: var(--text-xs);
}

/* 叠加层：图例（右上，上行/下行各占一行）。
   窄窗口下曲线会顶到右上角，这里用与卡片同色的光晕把文字从线条上「托」起来：
   比加白底块轻，也不会让人误以为是可点的控件。 */
.cv-legend {
  position: absolute;
  top: 4px;
  right: 6px;
  display: flex;
  flex-direction: column;
  gap: 1px;
  pointer-events: none;
}

.cv-legend span {
  display: inline-flex;
  align-items: center;
  justify-content: flex-end;
  gap: 4px;
  font-size: var(--text-xs);
  font-weight: var(--weight-medium);
  color: var(--text-secondary);
  text-shadow:
    0 0 3px var(--surface),
    0 0 3px var(--surface);
}

.cv-legend i {
  width: 6px;
  height: 6px;
  border-radius: 50%;
  flex: 0 0 auto;
}

.cv-legend .lg-up i {
  background: var(--c-chart-up);
}

.cv-legend .lg-down i {
  background: var(--c-chart-down);
}

/* 悬停数值浮层 */
.cv-tooltip {
  position: absolute;
  background: var(--c-card);
  border: 1px solid var(--c-border);
  border-radius: 4px;
  padding: 2px 8px;
  font-size: var(--text-xs);
  line-height: 1.2;
  z-index: 1000;
  pointer-events: none;
  white-space: nowrap;
  box-shadow: var(--shadow-menu);
}

.cv-tt-time {
  color: var(--c-text-sub);
  margin-bottom: 2px;
}

.cv-tt-up {
  color: var(--c-chart-up);
  font-weight: 500;
}

.cv-tt-down {
  color: var(--c-chart-down);
  font-weight: 500;
}

/* 度量卡：列数随宽度自适应（4 → 2 → 1）。
   窄窗固定两列，避免 auto-fit 排成 3+1 的孤儿行。 */
.stat-grid {
  flex: 0 0 auto;
  display: grid;
  grid-template-columns: repeat(auto-fit, minmax(min(160px, 100%), 1fr));
  gap: var(--space-3);
}

.stat-card {
  display: flex;
  align-items: center;
  padding: var(--space-3) var(--space-4);
  min-width: 0;
}

/* 内容区不足 700px 时固定两列：auto-fit 会排出 3+1 的孤儿行 */
@container main (max-width: 700px) {
  .stat-grid {
    grid-template-columns: repeat(2, minmax(0, 1fr));
  }
}

/* 网站测速 / IP 信息：双卡并排（窄窗自动换行为单列），Clash Verge 首页同款。
   min(340px, 100%)：容器比 340px 窄时轨道跟随收缩，卡片不会向右溢出 */
.duo-grid {
  flex: 0 0 auto;
  display: grid;
  grid-template-columns: repeat(auto-fit, minmax(min(340px, 100%), 1fr));
  gap: var(--space-4);
}

.duo-card {
  min-width: 0;
}

.duo-refresh {
  width: 30px;
  height: 30px;
  flex: 0 0 auto;
  border: none;
  background: transparent;
  border-radius: var(--radius-control);
  color: var(--text-secondary);
  cursor: pointer;
  display: flex;
  align-items: center;
  justify-content: center;
  font-size: var(--text-sm);
}

.duo-refresh:hover:not(:disabled) {
  background: var(--surface-muted);
  color: var(--accent);
}

.ip-badge {
  display: inline-flex;
  align-items: center;
  gap: 5px;
  flex: 0 0 auto;
  padding: 1px 8px;
  border-radius: var(--radius-pill);
  font-size: var(--text-xs);
  font-weight: var(--weight-medium);
  white-space: nowrap;
  color: var(--text-secondary);
  background: var(--surface-muted);
}

.ip-badge.proxied {
  color: var(--accent);
}

.duo-refresh:disabled {
  cursor: default;
  opacity: 0.55;
}

.spinning {
  display: inline-block;
  animation: duo-spin 1s linear infinite;
}

@keyframes duo-spin {
  to {
    transform: rotate(360deg);
  }
}

/* 右键菜单：编辑 / 删除（透明蒙版点击即关） */
.ctx-mask {
  position: fixed;
  inset: 0;
  z-index: 1100;
}

.ctx-menu {
  position: fixed;
  min-width: 120px;
  padding: 4px;
  background: var(--c-card);
  border: 1px solid var(--c-border);
  border-radius: var(--radius-md);
  box-shadow: var(--shadow-menu);
  display: flex;
  flex-direction: column;
}

.ctx-item {
  display: flex;
  align-items: center;
  gap: 8px;
  border: none;
  background: transparent;
  color: var(--c-text);
  font-size: var(--text-xs);
  padding: 7px 10px;
  border-radius: var(--radius-sm);
  cursor: pointer;
  text-align: left;
}

.ctx-item i {
  width: 14px;
  font-size: var(--text-xs);
  color: var(--c-text-sub);
}

.ctx-item:hover {
  background: var(--c-hover);
}

.ctx-item.ctx-danger:hover {
  background: color-mix(in srgb, var(--c-error) 10%, transparent);
}

.ctx-item.ctx-danger:hover i {
  color: var(--c-error);
}

/* 新增/编辑测试点弹窗：灰色蒙版 + 居中卡片 */
.modal-mask {
  position: fixed;
  inset: 0;
  z-index: 1200;
  background: rgba(0, 0, 0, 0.42);
  display: flex;
  align-items: center;
  justify-content: center;
}

.modal-card {
  width: 330px;
  max-width: calc(100vw - 32px);
  background: var(--c-card);
  border-radius: var(--radius-lg);
  padding: 16px;
  box-shadow: var(--shadow-floating);
  display: flex;
  flex-direction: column;
  gap: 12px;
}

.modal-title {
  font-size: var(--text-sm);
  font-weight: var(--weight-heading);
}

.modal-btns {
  display: flex;
  justify-content: flex-end;
  gap: 8px;
  margin-top: 2px;
}

.modal-btns .btn {
  height: 30px;
  padding: 0 14px;
  font-size: var(--text-xs);
}

/* 浮动标签输入框：聚焦/有值时标签浮到上边框线上 */
.ff {
  position: relative;
  height: 40px;
  border: 1px solid var(--c-border);
  border-radius: var(--radius-sm);
  background: var(--c-card);
}

.ff input {
  width: 100%;
  height: 100%;
  border: none;
  outline: none;
  background: transparent;
  padding: 0 10px;
  font-size: var(--text-sm);
  color: var(--c-text);
}

/* 同 LogTab：outline:none 会盖掉全局焦点环，键盘用户需要显式补回。 */
.ff input:focus-visible {
  outline: 2px solid var(--c-info);
  outline-offset: -2px;
}

.ff label {
  position: absolute;
  left: 10px;
  top: 50%;
  transform: translateY(-50%);
  font-size: var(--text-sm);
  color: var(--c-hint);
  pointer-events: none;
  padding: 0 4px;
  transition: all 0.14s ease;
  white-space: nowrap;
}

.ff input:focus + label,
.ff input:not(:placeholder-shown) + label {
  top: 0;
  font-size: var(--text-xs);
  color: var(--c-info);
  background: var(--c-card);
}

.ff input:focus {
  border-radius: var(--radius-sm);
  box-shadow: 0 0 0 1px var(--c-info) inset;
}

/* 图标字段：左侧实时预览（图标图或首字母） */
.ff.has-preview input {
  padding-left: 44px;
}

.ff.has-preview label {
  left: 44px;
}

.ff.has-preview input:focus + label,
.ff.has-preview input:not(:placeholder-shown) + label {
  left: 10px;
}

.ff-preview {
  position: absolute;
  left: 9px;
  top: 50%;
  transform: translateY(-50%);
  width: 22px;
  height: 22px;
  border-radius: 6px;
  display: flex;
  align-items: center;
  justify-content: center;
  overflow: hidden;
  background: var(--c-hover);
  color: var(--c-text-sub);
  font-size: var(--text-xs);
  font-weight: var(--weight-heading);
  flex: 0 0 auto;
}

.ff-preview img {
  width: 14px;
  height: 14px;
  object-fit: contain;
  display: block;
}

/* 测速站点瓦片（品牌色圆角块内嵌白色官方图标 + 站点名 + 阈值配色延迟）：
   列数随卡片宽度自适应——每列最小 ~104px（再窄会拥挤），行内铺满不留空；
   窄卡 3 列、宽卡 4-7 列自然过渡，站点多时自动换行 */
.lat-grid {
  display: grid;
  grid-template-columns: repeat(auto-fill, minmax(min(104px, 100%), 1fr));
  gap: 6px;
  /* 站点较多时瓦片区内部滚动（约 3 行高度），卡片头与右邻 IP 卡布局不受影响 */
  max-height: 286px;
  overflow-y: auto;
}

.lat-item {
  display: flex;
  flex-direction: column;
  align-items: center;
  gap: 4px;
  padding: 10px 4px 8px;
  border: none;
  background: transparent;
  border-radius: var(--radius-sm);
  cursor: pointer;
  font: inherit;
  color: inherit;
  min-width: 0;
}

.lat-item:hover:not(:disabled) {
  background: var(--c-hover);
}

.lat-item:disabled {
  cursor: default;
}

.lat-empty {
  font-size: var(--text-xs);
  color: var(--c-hint);
  padding: 4px 0 2px;
}

.lat-avatar {
  width: 34px;
  height: 34px;
  border-radius: 10px;
  display: flex;
  align-items: center;
  justify-content: center;
  color: #fff;
  font-size: 14px;
  font-weight: var(--weight-heading);
  line-height: 1;
  flex: 0 0 auto;
  overflow: hidden;
}

.lat-icon {
  width: 24px;
  height: 24px;
  display: block;
  /* 彩色品牌 logo 自带构图，放大到 24px 才能看清，不做额外缩放 */
  flex: 0 0 auto;
}

.lat-name {
  font-size: var(--text-xs);
  color: var(--c-text-sub);
  white-space: nowrap;
  overflow: hidden;
  text-overflow: ellipsis;
  max-width: 100%;
}

.lat-ms {
  font-size: var(--text-sm);
  font-weight: var(--weight-heading);
  line-height: 1;
  white-space: nowrap;
}

.lat-ms i {
  font-size: var(--text-xs);
}

.lat-ms.good {
  color: var(--c-success);
}

.lat-ms.mid {
  color: var(--c-warning);
}

.lat-ms.bad {
  color: var(--c-error);
}

.lat-ms.pending {
  color: var(--c-hint);
  font-weight: var(--weight-medium);
}

/* 未测速：显示「测试」胶囊，点击即测该站 */
/* 未测速：默认一个中性占位符，hover / 聚焦时才提示「测试」。
   六个瓦片各挂一枚常驻的蓝色胶囊会把整张卡变成按钮墙。 */
.lat-ms.todo {
  color: var(--text-muted);
  background: none;
  padding: 0;
  font-size: var(--text-sm);
  font-weight: var(--weight-regular);
}

.lat-ms.todo .lat-hint {
  display: none;
  color: var(--accent);
  font-weight: var(--weight-medium);
}

.lat-item:hover .lat-ms.todo .lat-idle,
.lat-item:focus-visible .lat-ms.todo .lat-idle {
  display: none;
}

.lat-item:hover .lat-ms.todo .lat-hint,
.lat-item:focus-visible .lat-ms.todo .lat-hint {
  display: inline;
}

/* IP 信息行：标签 + 值，IP 值可点击复制 */
.ip-body {
  display: flex;
  flex-direction: column;
  gap: 9px;
  padding-top: 2px;
}

.ip-row {
  display: flex;
  align-items: baseline;
  gap: 10px;
  min-width: 0;
}

.ip-label {
  flex: 0 0 auto;
  width: 56px;
  font-size: var(--text-xs);
  color: var(--c-text-sub);
}

.ip-value {
  font-size: var(--text-sm);
  font-weight: var(--weight-medium);
  min-width: 0;
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
}

/* 长运营商名可换行，不再截断 */
.ip-value.wrap {
  white-space: normal;
  overflow-wrap: anywhere;
  line-height: 1.45;
}

.ip-value.mono {
  font-family: ui-monospace, 'Cascadia Mono', Consolas, monospace;
  cursor: pointer;
}

.ip-value.mono:hover {
  color: var(--c-info);
}
</style>
