<script setup lang="ts">
import AppDialog from './AppDialog.vue'
import ImageViewer from './ImageViewer.vue'

withDefaults(defineProps<{
  open: boolean
  src: string
  alt?: string
  filename?: string
  mime?: string
  file?: File | null
  headingId?: string
}>(), { alt: '', filename: '', mime: '', file: null, headingId: 'fragmentImagePreviewTitle' })
const emit = defineEmits<{ 'update:open': [value: boolean] }>()
</script>

<template>
  <AppDialog
    :open="open"
    dialog-class="fragment-image-preview-dialog"
    :labelledby="headingId"
    @update:open="emit('update:open', $event)"
  >
    <ImageViewer
      v-if="open"
      :src="src"
      :alt="alt"
      :filename="filename"
      :mime="mime"
      :file="file"
      :heading-id="headingId"
      show-header
      show-close
      @close="emit('update:open', false)"
    />
  </AppDialog>
</template>
