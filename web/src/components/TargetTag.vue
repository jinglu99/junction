<template>
  <el-tag :type="type" size="small" :effect="id === 'DIRECT' || id === 'REJECT' ? 'light' : 'plain'" disable-transitions>{{ name }}</el-tag>
</template>

<script setup lang="ts">
import { computed } from 'vue'
import { store } from '../stores/config'

const props = defineProps<{ id: string }>()
const name = computed(() => {
  if (props.id === 'DIRECT' || props.id === 'REJECT') return props.id
  return store.working.groups.find((g) => g.id === props.id)?.name ?? '（已删除）'
})
const type = computed(() => (props.id === 'DIRECT' ? 'success' : props.id === 'REJECT' ? 'danger' : 'primary'))
</script>
