<template>
  <el-select :model-value="modelValue" filterable :placeholder="placeholder ?? '选择分组'" :clearable="clearable" style="width: 100%" @update:model-value="(v: string) => emit('update:modelValue', v)">
    <el-option-group label="分组">
      <el-option v-for="g in groups" :key="g.id" :label="g.name" :value="g.id">
        <span>{{ g.name }}</span>
        <span class="muted desc">{{ GROUP_TYPE_LABEL[g.type] }}</span>
      </el-option>
    </el-option-group>
    <el-option-group v-if="!groupsOnly" label="内置">
      <el-option label="DIRECT（直连）" value="DIRECT" />
      <el-option label="REJECT（拒绝）" value="REJECT" />
    </el-option-group>
  </el-select>
</template>

<script setup lang="ts">
import { computed } from 'vue'
import { store } from '../stores/config'
import { GROUP_TYPE_LABEL } from '../utils'

const props = defineProps<{ modelValue?: string; groupsOnly?: boolean; exclude?: string; placeholder?: string; clearable?: boolean }>()
const emit = defineEmits<{ 'update:modelValue': [v: string] }>()
const groups = computed(() => [...store.working.groups].sort((a, b) => a.order - b.order).filter((g) => g.id !== props.exclude))
</script>

<style scoped>
.desc {
  float: right;
  font-size: 12px;
  margin-left: 16px;
}
</style>
