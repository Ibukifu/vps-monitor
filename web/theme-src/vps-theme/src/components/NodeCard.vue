<script setup lang="ts">
import type { PingTaskRow } from '@/composables/useNodePingTaskDisplay'
import type { NodeData } from '@/stores/nodes'
import { Icon } from '@iconify/vue'
import { computed } from 'vue'
import { CardX } from '@/components/ui/card-x'
import { DataTooltip } from '@/components/ui/data-tooltip'
import { ProgressThin } from '@/components/ui/progress-thin'
import { useNodeCardPingTasks } from '@/composables/useNodePingTaskDisplay'
import { useAppStore } from '@/stores/app'
import { formatBytesPerSecondWithConfig, formatBytesWithConfig, formatDateTime, getStatus, getUptimeDays } from '@/utils/helper'
import { getDiskPercentage, getMemoryPercentage, getTrafficUsed, getTrafficUsedPercentage, hasTrafficLimit } from '@/utils/nodeMetricsHelper'
import { getOSImage, getOSName } from '@/utils/osImageHelper'
import { getRegionCode, getRegionDisplayName } from '@/utils/regionHelper'
import { formatPriceWithCycle, getDaysUntilExpired, getExpireStatus } from '@/utils/tagHelper'

const props = withDefaults(defineProps<{
  node: NodeData
  reduceMotion?: boolean
  disabled?: boolean
}>(), {
  reduceMotion: false,
  disabled: false,
})
const emit = defineEmits<{
  click: []
  pingClick: []
}>()
const appStore = useAppStore()

const nodeCardXSize = computed(() => appStore.nodeCardSize === 'large' ? 'large' : 'medium')
const nodeCardContentClass = computed(() => appStore.nodeCardSize === 'large' ? 'gap-4' : 'gap-3')
const nodeCardMetricBoxClass = computed(() => appStore.nodeCardSize === 'compact' ? 'px-1.5 py-1.5' : 'px-2 py-1.5')

const formatBytes = (bytes: number) => formatBytesWithConfig(bytes, appStore.byteDecimals)
const formatBytesPerSecond = (bytes: number) => formatBytesPerSecondWithConfig(bytes, appStore.byteDecimals)
const offlineTime = computed(() => formatDateTime(props.node.time))

const cpuStatus = computed(() => getStatus(props.node.cpu ?? 0))
const memPercentage = computed(() => getMemoryPercentage(props.node))
const memStatus = computed(() => getStatus(memPercentage.value))
const diskPercentage = computed(() => getDiskPercentage(props.node))
const diskStatus = computed(() => getStatus(diskPercentage.value))
const trafficUsedPercentage = computed(() => getTrafficUsedPercentage(props.node))
const trafficUsed = computed(() => getTrafficUsed(props.node))

const { taskRows } = useNodeCardPingTasks(
  () => props.node.uuid,
  { taskOrder: () => props.node.ping_task_order ?? [] },
)

const trafficStatus = computed(() => {
  if (!hasTrafficLimit(props.node))
    return 'success'
  if (trafficUsedPercentage.value >= 95)
    return 'error'
  if (trafficUsedPercentage.value >= 80)
    return 'warning'
  if (trafficUsedPercentage.value >= 60)
    return 'info'
  return 'success'
})

const trafficPercentageClass = computed(() => {
  if (!hasTrafficLimit(props.node))
    return 'text-muted-foreground'
  if (trafficUsedPercentage.value >= 95)
    return 'text-red-500'
  if (trafficUsedPercentage.value >= 80)
    return 'text-orange-500'
  if (trafficUsedPercentage.value >= 60)
    return 'text-yellow-500'
  return 'text-green-600'
})

const uptimeDaysText = computed(() => {
  const days = getUptimeDays(props.node.uptime)
  return appStore.lang === 'zh-CN' ? `在线 ${days} 天` : `${days} days online`
})

const expireTagText = computed(() => {
  if (!props.node.expired_at || String(props.node.expired_at).startsWith('0001-01-01'))
    return ''
  const status = getExpireStatus(props.node.expired_at)
  const days = getDaysUntilExpired(props.node.expired_at)
  if (status === 'expired')
    return appStore.lang === 'zh-CN' ? '已过期' : 'Expired'
  if (status === 'long_term')
    return appStore.lang === 'zh-CN' ? '长期' : 'Long-term'
  return appStore.lang === 'zh-CN' ? `剩余 ${days} 天` : `${days}d left`
})

const expireTagClass = computed(() => {
  const status = getExpireStatus(props.node.expired_at)
  if (status === 'expired')
    return 'bg-red-500/15 text-red-500'
  const days = getDaysUntilExpired(props.node.expired_at)
  if (days <= 3)
    return 'bg-orange-500/15 text-orange-500'
  return 'bg-blue-500/10 text-blue-400'
})

const priceTagText = computed(() => {
  if (!props.node.price || props.node.price <= 0)
    return ''
  return formatPriceWithCycle(props.node.price, props.node.billing_cycle, props.node.currency, appStore.lang)
})

function getRegionAltText(region: string): string {
  return getRegionDisplayName(region) || getRegionCode(region)
}

function hasRegion(region: string | null | undefined): boolean {
  return Boolean(region?.trim())
}

function taskSummary(): string {
  const count = taskRows.value[0]?.id === 'empty' ? 0 : taskRows.value.length
  if (count === 3)
    return '三网'
  return count > 0 ? `${count} 项` : ''
}

function barsFor(row: PingTaskRow, metric: 'latency' | 'loss') {
  return metric === 'latency' ? row.latencyBars : row.lossBars
}

function displayFor(row: PingTaskRow, metric: 'latency' | 'loss') {
  return metric === 'latency' ? row.latencyDisplay : row.lossDisplay
}

function activateCard() {
  if (!props.disabled)
    emit('click')
}
</script>

<template>
  <CardX
    :hoverable="!props.disabled"
    :size="nodeCardXSize"
    class="node-card w-full border-none shadow-[0_0_0_3px] shadow-transparent transition-all duration-200 rounded-xl"
    :class="[
      !props.node.online && '!shadow-red-500/30',
      props.disabled ? 'cursor-not-allowed opacity-80' : 'cursor-pointer',
    ]"
    role="button"
    :tabindex="props.disabled ? -1 : 0"
    :aria-disabled="props.disabled"
    :aria-label="props.disabled ? `节点 ${props.node.name}，登录后可查看详情` : `查看节点 ${props.node.name} 详情`"
    :title="props.disabled ? '登录后可查看节点详情' : undefined"
    @click="activateCard"
    @keydown.enter.prevent="activateCard"
    @keydown.space.prevent="activateCard"
  >
    <template #header>
      <div class="flex items-center gap-2 min-w-0">
        <div class="relative size-2.5 shrink-0">
          <span class="size-2.5 rounded-full block" :class="props.node.online ? 'bg-green-500' : 'bg-red-500'" />
          <span
            v-if="!props.reduceMotion"
            class="animate-ping absolute inset-0 rounded-full opacity-60"
            :class="props.node.online ? 'bg-green-500' : 'bg-red-500'"
          />
        </div>
        <span class="text-sm font-bold flex-1 min-w-0 truncate">{{ props.node.name }}</span>
      </div>
    </template>

    <template #header-extra>
      <div class="flex gap-1.5 items-center shrink-0">
        <img :src="getOSImage(props.node.os)" :alt="getOSName(props.node.os)" class="size-4">
        <img
          v-if="hasRegion(props.node.region)"
          :src="`/images/flags/${getRegionCode(props.node.region)}.svg`"
          :alt="getRegionAltText(props.node.region)"
          class="size-5 shrink-0"
        >
      </div>
    </template>

    <template #default>
      <div class="flex flex-col relative" :class="nodeCardContentClass">
        <div class="relative z-20 flex items-center gap-1.5 -mt-1 h-[19px] overflow-hidden">
          <span class="shrink-0 text-[11px] px-2 py-0.5 rounded-full bg-slate-500/10 text-muted-foreground leading-tight">
            {{ uptimeDaysText }}
          </span>
          <span
            v-if="expireTagText"
            class="shrink-0 text-[11px] px-2 py-0.5 rounded-full leading-tight"
            :class="expireTagClass"
          >
            {{ expireTagText }}
          </span>
          <span
            v-if="priceTagText"
            class="shrink-0 text-[11px] px-2 py-0.5 rounded-full bg-slate-500/10 text-muted-foreground leading-tight"
          >
            {{ priceTagText }}
          </span>
        </div>

        <div class="grid grid-cols-2 gap-x-4 gap-y-2.5">
          <div class="flex flex-col gap-1">
            <div class="flex justify-between text-xs">
              <span class="text-muted-foreground">CPU</span>
              <span class="tabular-nums font-medium">{{ (props.node.cpu ?? 0).toFixed(1) }}%</span>
            </div>
            <ProgressThin :percentage="props.node.cpu ?? 0" :status="cpuStatus" :height="4" />
          </div>

          <div class="flex flex-col gap-1">
            <div class="flex justify-between text-xs">
              <span class="text-muted-foreground">内存</span>
              <span class="tabular-nums font-medium">{{ memPercentage.toFixed(1) }}%</span>
            </div>
            <ProgressThin :percentage="memPercentage" :status="memStatus" :height="4" />
            <div class="text-[11px] text-muted-foreground tabular-nums text-right leading-tight">
              {{ formatBytes(props.node.ram) }} / {{ formatBytes(props.node.mem_total) }}
            </div>
          </div>

          <div class="flex flex-col gap-1">
            <div class="flex justify-between text-xs">
              <span class="text-muted-foreground">硬盘</span>
              <span class="tabular-nums font-medium">{{ diskPercentage.toFixed(1) }}%</span>
            </div>
            <ProgressThin :percentage="diskPercentage" :status="diskStatus" :height="4" />
            <div class="text-[11px] text-muted-foreground tabular-nums text-right leading-tight">
              {{ formatBytes(props.node.disk) }} / {{ formatBytes(props.node.disk_total) }}
            </div>
          </div>

          <div class="flex flex-col gap-1">
            <div class="flex justify-between text-xs">
              <span class="text-muted-foreground">流量</span>
              <span class="tabular-nums font-medium" :class="trafficPercentageClass">
                {{ hasTrafficLimit(props.node) ? `${trafficUsedPercentage.toFixed(1)}%` : '∞' }}
              </span>
            </div>
            <ProgressThin :percentage="hasTrafficLimit(props.node) ? trafficUsedPercentage : 0" :status="trafficStatus" :height="4" />
            <div class="text-[11px] text-muted-foreground tabular-nums text-right leading-tight">
              {{ formatBytes(trafficUsed) }} / {{ hasTrafficLimit(props.node) ? formatBytes(props.node.traffic_limit) : '∞' }}
            </div>
          </div>
        </div>

        <div class="grid grid-cols-2 gap-2">
          <div class="flex flex-col gap-1 bg-slate-500/5 rounded-lg" :class="nodeCardMetricBoxClass">
            <div class="flex items-center gap-1 text-[11px] tabular-nums">
              <Icon icon="tabler:chevron-up" class="size-3 text-green-500 shrink-0" />
              <span class="text-green-600 dark:text-green-400 truncate">{{ formatBytesPerSecond(props.node.net_out) }}</span>
            </div>
            <div class="flex items-center gap-1 text-[11px] tabular-nums">
              <Icon icon="tabler:chevron-down" class="size-3 text-blue-500 shrink-0" />
              <span class="text-blue-600 dark:text-blue-400 truncate">{{ formatBytesPerSecond(props.node.net_in) }}</span>
            </div>
          </div>

          <div class="flex flex-col gap-1 bg-slate-500/5 rounded-lg" :class="nodeCardMetricBoxClass">
            <div class="flex items-center gap-1 text-[11px] tabular-nums">
              <Icon icon="tabler:upload" class="size-3 text-muted-foreground shrink-0" />
              <span class="text-muted-foreground truncate">{{ formatBytes(props.node.net_total_up) }}</span>
            </div>
            <div class="flex items-center gap-1 text-[11px] tabular-nums">
              <Icon icon="tabler:download" class="size-3 text-muted-foreground shrink-0" />
              <span class="text-muted-foreground truncate">{{ formatBytes(props.node.net_total_down) }}</span>
            </div>
          </div>
        </div>

        <div class="grid grid-cols-2 gap-x-3 gap-y-1 pt-2 border-t border-slate-500/10" @click.stop="emit('pingClick')">
          <div v-for="metric in (['latency', 'loss'] as const)" :key="metric" class="flex flex-col gap-1 min-w-0">
            <div class="flex items-center justify-between text-[11px] text-muted-foreground mb-0.5">
              <span>{{ metric === 'latency' ? '延迟' : '丢包' }}</span>
              <span class="truncate">{{ taskSummary() }}</span>
            </div>
            <div v-for="row in taskRows" :key="`${metric}-${row.id}`" class="flex flex-col gap-0.5 min-w-0">
              <div class="flex items-center justify-between text-[11px] gap-1 min-w-0">
                <div class="flex items-center gap-1 min-w-0">
                  <span class="size-1.5 rounded-full shrink-0" :class="row.dotClass" />
                  <span class="truncate text-muted-foreground">{{ row.label }}</span>
                </div>
                <span class="tabular-nums font-medium shrink-0">{{ displayFor(row, metric) }}</span>
              </div>
              <div class="flex items-center gap-[2px] h-2">
                <DataTooltip
                  v-for="(bar, idx) in barsFor(row, metric)"
                  :key="idx"
                  :content="bar.tooltip"
                  class="flex-1 h-full"
                >
                  <span class="block w-full h-full rounded-[1px]" :class="bar.className" />
                </DataTooltip>
              </div>
            </div>
          </div>
        </div>

        <div
          v-if="!props.node.online"
          class="absolute inset-0 bg-background/60 backdrop-blur-[2px] rounded-xl flex items-center justify-center z-10"
        >
          <div class="flex flex-col items-center gap-1 px-4 py-2 rounded-lg bg-red-500/10 border border-red-500/20">
            <span class="text-sm font-medium text-red-500">已离线</span>
            <span v-if="offlineTime" class="text-[11px] text-muted-foreground">{{ offlineTime }}</span>
          </div>
        </div>
      </div>
    </template>
  </CardX>
</template>
