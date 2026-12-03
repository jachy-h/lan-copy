<script setup lang="ts">
export interface FileEntry { name: string; path: string; directory: boolean; modified: string; size: number; previewType?: string; table?: boolean; protected?: boolean; containsProtected?: boolean }
const props = defineProps<{
  item: FileEntry; selected: boolean; tabindex: number; searchResult: boolean; recent: boolean;
  icon: string; type: string; date: string; sizeLabel: string; previewUrl: string; thumbnailUrl: string;
  parts: { text: string; mark: boolean }[]; selectionMode?: boolean;
}>()
const emit = defineEmits<{
  select: [item: FileEntry, event: MouseEvent | KeyboardEvent]; open: [item: FileEntry, trigger: HTMLElement]; navigate: [path: string];
  menu: [event: MouseEvent, item: FileEntry]; key: [event: KeyboardEvent, item: FileEntry]; table: [item: FileEntry, trigger: HTMLElement];
  dragstart: [event: DragEvent, item: FileEntry]; dragover: [event: DragEvent, item: FileEntry]; dragleave: [event: DragEvent]; drop: [event: DragEvent, item: FileEntry]
}>()
function openName(event: MouseEvent) {
  if (props.selectionMode) { event.preventDefault(); event.stopPropagation(); emit('select', props.item, event); return }
  if (event.button !== 0 || event.metaKey || event.ctrlKey || event.shiftKey || event.altKey) return
  event.preventDefault(); emit('open', props.item, event.currentTarget as HTMLElement)
}
function openFolder(event: MouseEvent) {
  if (props.selectionMode) { emit('select', props.item, event); return }
  emit('navigate', props.item.path)
}
function openTableTag(event: MouseEvent) {
  if (props.selectionMode) { emit('select', props.item, event); return }
  emit('table', props.item, event.currentTarget as HTMLElement)
}
function onKey(event: KeyboardEvent) {
  emit('key', event, props.item)
  if (event.defaultPrevented) return
  if (event.key === 'ContextMenu' || (event.shiftKey && event.key === 'F10')) {
    event.preventDefault()
    emit('menu', event as unknown as MouseEvent, props.item)
  }
}
</script>

<template>
  <article class="file-row explorer-row" :class="{ selected, 'search-result': searchResult }" :data-path="item.path" role="row" :aria-selected="selected" :tabindex="tabindex" :draggable="!item.protected&&!item.containsProtected" @click="emit('select',item,$event)" @dblclick="!($event.target as Element).closest('button,a')&&emit('open',item,$event.currentTarget as HTMLElement)" @keydown="onKey" @dragstart="emit('dragstart',$event,item)" @dragover="item.directory&&emit('dragover',$event,item)" @dragleave="emit('dragleave',$event)" @drop="item.directory&&emit('drop',$event,item)">
    <div class="file-main name-cell" role="gridcell"><div class="file-icon" :class="{'folder-icon':item.directory}" aria-hidden="true"><svg v-if="item.directory" class="folder-glyph" viewBox="0 0 24 24"><path d="M3 6.5A2.5 2.5 0 0 1 5.5 4h4l2 2h7A2.5 2.5 0 0 1 21 8.5v8A2.5 2.5 0 0 1 18.5 19h-13A2.5 2.5 0 0 1 3 16.5z"/></svg><template v-else>{{ icon }}</template><img v-if="!item.directory&&item.previewType?.startsWith('image/')" :src="thumbnailUrl" alt="" loading="lazy" decoding="async" width="128" height="128" draggable="false" @load="($event.currentTarget as HTMLImageElement).parentElement?.classList.add('has-thumbnail')" @error="($event.currentTarget as HTMLImageElement).remove()"></div>
      <button v-if="item.directory" class="file-name folder-name" type="button" tabindex="-1" :title="item.name" @click.stop="openFolder"><template v-for="(part,index) in parts" :key="index"><mark v-if="part.mark">{{ part.text }}</mark><template v-else>{{ part.text }}</template></template></button>
      <a v-else-if="item.previewType" class="file-name download-name" tabindex="-1" :href="previewUrl" :title="item.name" @click="openName"><template v-for="(part,index) in parts" :key="index"><mark v-if="part.mark">{{ part.text }}</mark><template v-else>{{ part.text }}</template></template></a>
      <a v-else class="file-name download-name preview-unavailable" href="#" tabindex="-1" :title="`${item.name}（该文件格式暂不支持预览）`" @click.prevent="emit('open',item,$event.currentTarget as HTMLElement)"><template v-for="(part,index) in parts" :key="index"><mark v-if="part.mark">{{ part.text }}</mark><template v-else>{{ part.text }}</template></template></a>
      <button v-if="!item.directory&&item.table&&!item.protected" class="file-tag table-tag" type="button" tabindex="-1" title="打开智能表格" :aria-label="`打开智能表格：${item.name}`" @click.stop="openTableTag">表格</button>
      <span v-if="item.protected" class="file-tag protection-tag">保护</span>
      <span v-if="!item.directory&&recent" class="file-tag recent-tag" title="最近 4 小时内修改" aria-label="新：最近 4 小时内修改">新</span>
    </div>
    <div class="file-cell modified-cell" role="gridcell">{{ date }}</div><div class="file-cell type-cell" role="gridcell">{{ type }}</div><div class="file-cell size-cell" role="gridcell">{{ sizeLabel }}</div><div class="explorer-actions"><button class="secondary row-menu-button" type="button" tabindex="-1" :aria-label="`更多操作：${item.name}`" aria-haspopup="menu" @click="emit('menu',$event,item)">⋯</button></div>
  </article>
</template>
