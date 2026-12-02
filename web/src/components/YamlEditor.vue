<template>
  <div ref="host" class="yaml-editor" :style="{ height }" />
</template>

<script setup lang="ts">
import { onBeforeUnmount, onMounted, ref, watch } from 'vue'
import { EditorView, basicSetup } from 'codemirror'
import { Compartment, EditorState } from '@codemirror/state'
import { yaml } from '@codemirror/lang-yaml'
import { oneDark } from '@codemirror/theme-one-dark'
import { store } from '../stores/config'

const props = defineProps<{ modelValue: string; readonly?: boolean; height?: string; errorLines?: number[] }>()
const emit = defineEmits<{ 'update:modelValue': [v: string] }>()
const host = ref<HTMLElement>()
let view: EditorView | null = null
const theme = new Compartment()

const lightTheme = EditorView.theme({ '&': { backgroundColor: 'var(--card-bg)' }, '.cm-gutters': { backgroundColor: 'var(--el-fill-color-lighter)', border: 'none' } })

onMounted(() => {
  view = new EditorView({
    parent: host.value!,
    state: EditorState.create({
      doc: props.modelValue,
      extensions: [
        basicSetup,
        yaml(),
        EditorView.lineWrapping,
        EditorState.readOnly.of(!!props.readonly),
        EditorView.editable.of(!props.readonly),
        theme.of(store.theme === 'dark' ? oneDark : lightTheme),
        EditorView.updateListener.of((u) => {
          if (u.docChanged) emit('update:modelValue', u.state.doc.toString())
        }),
      ],
    }),
  })
})

watch(
  () => props.modelValue,
  (v) => {
    if (view && v !== view.state.doc.toString()) view.dispatch({ changes: { from: 0, to: view.state.doc.length, insert: v } })
  },
)
watch(
  () => store.theme,
  (t) => view?.dispatch({ effects: theme.reconfigure(t === 'dark' ? oneDark : lightTheme) }),
)
onBeforeUnmount(() => view?.destroy())
</script>

<style scoped>
.yaml-editor {
  border: 1px solid var(--border);
  border-radius: 6px;
  overflow: hidden;
  font-size: 12.5px;
}
.yaml-editor :deep(.cm-editor) {
  height: 100%;
}
.yaml-editor :deep(.cm-scroller) {
  font-family: var(--mono);
}
</style>
