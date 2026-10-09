<script setup lang="ts">
import { Check, ChevronDown, X } from '@lucide/vue';
import { computed, nextTick, onBeforeUnmount, ref, useId, type Component } from 'vue';

export interface SelectOption {
  value: string;
  label: string;
  icon?: Component;
}

const props = withDefaults(
  defineProps<{
    label: string;
    options: SelectOption[];
    icon?: Component;
    /** Value that means "no filter". With clearable, any other value highlights the pill and shows a clear button. */
    defaultValue?: string;
    clearable?: boolean;
  }>(),
  { defaultValue: '', clearable: false },
);
const model = defineModel<string>({ required: true });

const id = useId();
const root = ref<HTMLElement>();
const trigger = ref<HTMLButtonElement>();
const list = ref<HTMLElement>();
const open = ref(false);
const active = ref(-1);
const alignRight = ref(false);

const selectedIndex = computed(() => props.options.findIndex((o) => o.value === model.value));
const selected = computed(() => props.options[selectedIndex.value]);
const isSet = computed(() => props.clearable && model.value !== props.defaultValue);

function onDoc(e: PointerEvent) {
  if (root.value && !root.value.contains(e.target as Node)) close(false);
}

function show() {
  if (open.value) return;
  // Open towards whichever side has room for a menu up to 16rem wide.
  const r = trigger.value?.getBoundingClientRect();
  alignRight.value = !!r && r.left + 256 > window.innerWidth - 16;
  active.value = Math.max(0, selectedIndex.value);
  open.value = true;
  document.addEventListener('pointerdown', onDoc);
  void nextTick(scrollToActive);
}

function close(refocus = true) {
  if (!open.value) return;
  open.value = false;
  document.removeEventListener('pointerdown', onDoc);
  if (refocus) trigger.value?.focus();
}
onBeforeUnmount(() => document.removeEventListener('pointerdown', onDoc));

function pick(i: number) {
  const o = props.options[i];
  if (o) model.value = o.value;
  close();
}

function move(i: number) {
  const n = props.options.length;
  if (n === 0) return;
  active.value = (i + n) % n;
  void nextTick(scrollToActive);
}

function scrollToActive() {
  list.value
    ?.querySelector<HTMLElement>(`[data-index="${active.value}"]`)
    ?.scrollIntoView({ block: 'nearest' });
}

// Typeahead: letters typed in quick succession jump to the first matching option.
let typed = '';
let typedAt = 0;
function typeahead(ch: string) {
  const now = Date.now();
  typed = now - typedAt > 600 ? ch : typed + ch;
  typedAt = now;
  const q = typed.toLowerCase();
  const n = props.options.length;
  const start = typed.length === 1 ? active.value + 1 : active.value;
  for (let k = 0; k < n; k++) {
    const i = (start + k) % n;
    if (props.options[i]!.label.toLowerCase().startsWith(q)) return move(i);
  }
}

function onKey(e: KeyboardEvent) {
  if (!open.value) {
    if (['ArrowDown', 'ArrowUp', 'Enter', ' '].includes(e.key)) {
      e.preventDefault();
      show();
    }
    return;
  }
  switch (e.key) {
    case 'ArrowDown':
      move(active.value + 1);
      break;
    case 'ArrowUp':
      move(active.value - 1);
      break;
    case 'Home':
      move(0);
      break;
    case 'End':
      move(props.options.length - 1);
      break;
    case 'Enter':
    case ' ':
      pick(active.value);
      break;
    case 'Escape':
      close();
      break;
    case 'Tab':
      close(false);
      return;
    default:
      if (e.key.length === 1 && !e.metaKey && !e.ctrlKey && !e.altKey) typeahead(e.key);
      else return;
  }
  e.preventDefault();
}
</script>

<template>
  <div ref="root" class="relative">
    <div
      class="pill"
      :class="
        isSet
          ? 'border-accent/60 bg-accent/10 hover:bg-accent/15'
          : 'border-zinc-300 hover:bg-zinc-500/10 dark:border-zinc-700'
      "
    >
      <button
        ref="trigger"
        type="button"
        class="flex min-w-0 items-center gap-2 py-1.5 pl-3 outline-offset-0"
        :class="isSet ? 'pr-1' : 'pr-2.5'"
        role="combobox"
        aria-haspopup="listbox"
        :aria-expanded="open"
        :aria-controls="`${id}-list`"
        :aria-activedescendant="open && active >= 0 ? `${id}-${active}` : undefined"
        :aria-label="`${label}: ${selected?.label ?? ''}`"
        @click="open ? close() : show()"
        @keydown="onKey"
      >
        <component
          :is="icon"
          v-if="icon"
          class="h-4 w-4 shrink-0"
          :class="isSet ? 'text-accent' : 'text-zinc-500'"
          aria-hidden="true"
        />
        <span class="text-zinc-500">{{ label }}</span>
        <span class="truncate font-medium">{{ selected?.label }}</span>
        <ChevronDown
          v-if="!isSet"
          class="h-4 w-4 shrink-0 text-zinc-500 transition-transform duration-200"
          :class="{ 'rotate-180': open }"
          aria-hidden="true"
        />
      </button>
      <button
        v-if="isSet"
        type="button"
        class="mr-1 grid h-6 w-6 shrink-0 place-items-center rounded-full text-zinc-500 hover:bg-zinc-500/20 hover:text-zinc-900 dark:hover:text-zinc-100"
        :aria-label="`Clear ${label.toLowerCase()} filter`"
        @click="model = defaultValue"
      >
        <X class="h-3.5 w-3.5" aria-hidden="true" />
      </button>
    </div>

    <Transition
      enter-active-class="transition duration-150 ease-out"
      enter-from-class="opacity-0 -translate-y-1 scale-95"
      leave-active-class="transition duration-100 ease-in"
      leave-to-class="opacity-0 -translate-y-1 scale-95"
    >
      <ul
        v-if="open"
        :id="`${id}-list`"
        ref="list"
        role="listbox"
        :aria-label="label"
        class="absolute z-40 mt-2 max-h-72 w-max max-w-64 min-w-full overflow-y-auto rounded-xl border border-zinc-200 bg-white/95 p-1 shadow-2xl backdrop-blur dark:border-zinc-700 dark:bg-zinc-900/95"
        :class="alignRight ? 'right-0 origin-top-right' : 'left-0 origin-top-left'"
      >
        <li
          v-for="(o, i) in options"
          :id="`${id}-${i}`"
          :key="o.value"
          :data-index="i"
          role="option"
          :aria-selected="i === selectedIndex"
          class="flex cursor-pointer items-center gap-3 rounded-lg py-2 pr-3 pl-2.5 text-sm"
          :class="[
            i === active ? 'bg-zinc-100 dark:bg-zinc-800' : '',
            i === selectedIndex ? 'font-medium text-accent' : '',
          ]"
          @pointermove="active = i"
          @click="pick(i)"
        >
          <component
            :is="o.icon"
            v-if="o.icon"
            class="h-4 w-4 shrink-0 opacity-80"
            aria-hidden="true"
          />
          <span class="flex-1 truncate">{{ o.label }}</span>
          <Check
            class="h-4 w-4 shrink-0"
            :class="i === selectedIndex ? 'visible' : 'invisible'"
            aria-hidden="true"
          />
        </li>
      </ul>
    </Transition>
  </div>
</template>

<style scoped>
@reference '../../styles/main.css';
.pill {
  @apply flex items-center rounded-full border text-sm transition-colors;
}
</style>
