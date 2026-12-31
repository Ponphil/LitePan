<script setup lang="ts">
import { onMounted, onUnmounted, ref } from "vue";

const canvas = ref<HTMLCanvasElement>();
const theme = new MutationObserver(draw);

function draw() {
  const ctx = canvas.value!.getContext("2d");
  if (!ctx) return;
  ctx.setTransform(2, 0, 0, 2, 0, 0);
  ctx.clearRect(0, 0, 860, 210);
  const dark = document.documentElement.dataset.theme === "dark";
  const gradient = (colors: string[]) => {
    const g = ctx.createLinearGradient(80, 0, 828, 0);
    colors.forEach((c, i) => g.addColorStop(i / (colors.length - 1), c));
    return g;
  };
  const blue = gradient(dark ? ["#919bfd", "#6476ff", "#45a4ff", "#5ee8fc", "#48c5f6"] : ["#8588f6", "#696af4", "#3382ff", "#08bfdf", "#22b5e5"]);
  const green = gradient(dark ? ["#56a2ef", "#47e6fb", "#26edbf", "#49d4ff", "#9376ff"] : ["#7ddafa", "#3cc9e7", "#02bfa4", "#1cbeed", "#8f80ff"]);
  const light = gradient(["#ffffff", "#ffffff", "#e6ffff", "#ffffff"]);
  function path(t: number, back: boolean) {
    const p = new Path2D();
    if (back) {
      p.moveTo(0, 106 + 65 * t);
      p.bezierCurveTo(186, 12 + 150 * t, 315, 227 - 68 * t, 480, 112 + 28 * t);
      p.bezierCurveTo(643, -70 + 206 * t, 715, 208 - 182 * t, 891, 47 + 58 * t);
    } else {
      p.moveTo(0, 139 - 20 * t);
      p.bezierCurveTo(190, 200 - 32 * t, 308, -5 + 192 * t, 435, 91 + 67 * t);
      p.bezierCurveTo(604, 218 - 78 * t, 641, -95 + 128 * t, 889, 94 + 26 * t);
    }
    return p;
  }
  const stroke = (p: Path2D, color: CanvasGradient, width: number, opacity: number) => {
    ctx.globalAlpha = opacity;
    ctx.lineWidth = width;
    ctx.strokeStyle = color;
    ctx.stroke(p);
  };
  for (const back of [true, false]) {
    const tone = back ? green : blue;
    for (let i = 0; i <= 50; i++) {
      const t = i / 50, p = path(t, back);
      stroke(p, tone, 1.85, back ? .055 : .084);
      if (i % 3 === 0) stroke(p, tone, .9, (.14 + .42 * Math.pow(1 - t, 3)) * (dark ? 1.1 : 1));
      if (i === 1 || i === 5 || i === 46) stroke(p, light, 1.25, .86);
    }
    stroke(path(-.22, back), tone, .7, .27);
    stroke(path(1.21, back), tone, .75, .29);
  }
  for (let i = 0; i < 230; i++) {
    const x = 128 + ((i * 151.68) % 743), y = 106 + Math.cos(i * 41) * Math.sin(i * 8.2) * 89;
    ctx.beginPath();
    ctx.arc(x, y, i % 13 ? .85 : 1.6, 0, Math.PI * 2);
    ctx.fillStyle = i % 4 === 0 ? blue : light;
    ctx.globalAlpha = i % 4 === 0 ? .26 : .74;
    ctx.fill();
  }
}

onMounted(() => {
  draw();
  theme.observe(document.documentElement, { attributes: true, attributeFilter: ["data-theme"] });
});
onUnmounted(() => theme.disconnect());
</script>

<template>
  <canvas ref="canvas" width="1720" height="420" aria-hidden="true" />
</template>
