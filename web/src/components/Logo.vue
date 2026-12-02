<template>
  <svg :width="size" :height="size" viewBox="0 0 32 32" class="logo" aria-label="Junction">
    <defs>
      <linearGradient :id="gid" x1="0" y1="0" x2="1" y2="1">
        <stop offset="0" stop-color="#fb923c" />
        <stop offset="1" stop-color="#c2410c" />
      </linearGradient>
    </defs>
    <rect width="32" height="32" rx="8" :fill="`url(#${gid})`" />
    <g fill="none" stroke="#fff" stroke-width="2.2" stroke-linecap="round">
      <path d="M16 16L8 9" />
      <path d="M16 16l8-7" />
      <path d="M16 16v9" />
    </g>
    <circle cx="16" cy="16" r="3.8" fill="#fff" />
    <circle cx="8" cy="9" r="2.6" fill="#fff" />
    <circle cx="24" cy="9" r="2.6" fill="#fff" />
    <circle cx="16" cy="25" r="2.6" fill="#fff" />
  </svg>
</template>

<script setup lang="ts">
withDefaults(defineProps<{ size?: number }>(), { size: 28 })
const gid = `jg-${Math.random().toString(36).slice(2, 8)}`
</script>

<style scoped>
.logo {
  flex-shrink: 0;
  display: block;
}
</style>
