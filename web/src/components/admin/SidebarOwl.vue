<script setup lang="ts">
import { onBeforeUnmount, onMounted, ref } from "vue";
import lottie, { type AnimationItem } from "lottie-web/build/player/lottie_light";
// Owl head · Canh · https://lottiefiles.com/free-animation/owl-head-0m5ves79my
import owl from "@/assets/sidebar-owl.json";

const props = defineProps<{ playOnMount?: boolean }>();
const slot = ref<HTMLElement>();
let animation: AnimationItem | undefined;
let item: HTMLElement | null = null;
let ready = false;

const reduceMotion = window.matchMedia("(prefers-reduced-motion: reduce)");

function play() {
  if (ready && !reduceMotion.matches && animation?.isPaused) {
    animation.goToAndPlay(0, true);
  }
}

function onEnter(event: PointerEvent) {
  if (event.pointerType === "mouse") play();
}

function onMotionChange(event: MediaQueryListEvent) {
  if (event.matches && ready) animation?.goToAndStop(0, true);
}

onMounted(() => {
  if (!slot.value) return;
  item = slot.value.parentElement;
  item?.addEventListener("pointerenter", onEnter);
  reduceMotion.addEventListener("change", onMotionChange);
  const player = lottie.loadAnimation({
    container: slot.value,
    renderer: "svg",
    loop: false,
    autoplay: false,
    animationData: structuredClone(owl),
  });
  animation = player;
  player.addEventListener("DOMLoaded", () => {
    ready = true;
    player.goToAndStop(0, true);
    if (props.playOnMount) play();
  });
});

onBeforeUnmount(() => {
  item?.removeEventListener("pointerenter", onEnter);
  reduceMotion.removeEventListener("change", onMotionChange);
  animation?.destroy();
});
</script>

<template>
  <span ref="slot" class="sidebar-owl" aria-hidden="true" />
</template>

<style scoped>
.sidebar-owl {
  position: absolute;
  inset-inline-end: 8px;
  top: 50%;
  transform: translateY(-50%);
  width: 42px;
  height: 30px;
  pointer-events: none;
}
</style>
