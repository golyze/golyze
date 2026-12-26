<script setup lang="ts">
import { onMounted, onUnmounted, useTemplateRef } from 'vue';

const canvas = useTemplateRef('canvas');
let resize: ResizeObserver;
let scheme: MediaQueryList;

// Dots in waves, larger and smaller. Drawn once for a size and a color scheme.
const wave = (u: number, v: number) =>
  0.46 + 0.5 * Math.sin(u * 8.2 + Math.sin(v * 3.6) * 1.9 + 1.1) * Math.cos(v * 5.2 - u * 2.6 + 0.5);

function draw() {
  const { width, height } = canvas.value!.getBoundingClientRect();
  const scale = Math.min(devicePixelRatio, 2);
  const gap = width < 760 ? 11 : 15;
  Object.assign(canvas.value!, { width: width * scale, height: height * scale });
  const context = canvas.value!.getContext('2d')!;
  context.scale(scale, scale);
  context.fillStyle = getComputedStyle(canvas.value!).color;
  context.beginPath();
  for (let y = gap / 2; y < height; y += gap) {
    for (let x = gap / 2; x < width; x += gap) {
      const radius = gap * 0.46 * Math.max(0, Math.min(1, wave(x / width, y / height)));
      if (radius <= 0.45) continue;
      context.moveTo(x + radius, y);
      context.arc(x, y, radius, 0, 7);
    }
  }
  context.fill();
}

onMounted(() => {
  resize = new ResizeObserver(draw);
  resize.observe(canvas.value!);
  scheme = matchMedia('(prefers-color-scheme: dark)');
  scheme.addEventListener('change', draw);
});
onUnmounted(() => {
  resize.disconnect();
  scheme.removeEventListener('change', draw);
});
</script>

<template>
  <canvas ref="canvas" aria-hidden="true"></canvas>
</template>
