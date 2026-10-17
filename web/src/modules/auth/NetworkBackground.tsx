import { useEffect, useRef } from "react";

// NetworkBackground draws a slowly turning 3D field of silver points, with
// lines between near neighbours, behind the sign-in story panel. The panel is
// charcoal in every theme, so the colours are fixed rather than themed.

type Point = { x: number; y: number; z: number; r: number };

const LINK = 0.42; // 3D distance under which two points are joined
const DEPTH = 2.4; // camera distance from the centre of the field
const SPREAD = 1.25; // half-size of the field along the panel's longer side
const ZOOM = 0.45; // screen pixels per unit, as a share of the longer side

function reducedMotion() {
  return (
    document.documentElement.dataset.reduceMotion === "true" ||
    window.matchMedia("(prefers-reduced-motion: reduce)").matches
  );
}

// makePoints fills a box shaped like the panel; x and z share a size so the
// field keeps its footprint as it turns.
function makePoints(count: number, ax: number, ay: number): Point[] {
  const points: Point[] = [];
  for (let i = 0; i < count; i++) {
    points.push({
      x: (Math.random() * 2 - 1) * ax,
      y: (Math.random() * 2 - 1) * ay,
      z: (Math.random() * 2 - 1) * ax,
      r: 0.6 + Math.random() * 1.1,
    });
  }
  return points;
}

export function NetworkBackground() {
  const ref = useRef<HTMLCanvasElement>(null);

  useEffect(() => {
    const canvas = ref.current;
    const ctx = canvas?.getContext("2d");
    if (!canvas || !ctx) return;

    let width = 0;
    let height = 0;
    let points: Point[] = [];
    let frame = 0;
    let start = performance.now();
    let offset = 0;

    const resize = () => {
      const dpr = Math.min(window.devicePixelRatio || 1, 2);
      width = canvas.clientWidth;
      height = canvas.clientHeight;
      canvas.width = Math.round(width * dpr);
      canvas.height = Math.round(height * dpr);
      ctx.setTransform(dpr, 0, 0, dpr, 0, 0);
      // Density follows the panel's area, within limits that stay smooth.
      const longer = Math.max(width, height, 1);
      points = makePoints(
        Math.max(60, Math.min(170, Math.round((width * height) / 5200))),
        (SPREAD * width) / longer,
        (SPREAD * height) / longer,
      );
      draw(offset);
    };

    const draw = (t: number) => {
      ctx.clearRect(0, 0, width, height);
      const yaw = t * 0.00004;
      const pitch = Math.sin(t * 0.00003) * 0.25;
      const cy = Math.cos(yaw);
      const sy = Math.sin(yaw);
      const cp = Math.cos(pitch);
      const sp = Math.sin(pitch);
      const scale = Math.max(width, height) * ZOOM;

      // Rotate every point, then project it with a simple perspective.
      const projected = points.map((p) => {
        const x1 = p.x * cy - p.z * sy;
        const z1 = p.x * sy + p.z * cy;
        const y1 = p.y * cp - z1 * sp;
        const z2 = p.y * sp + z1 * cp;
        const f = DEPTH / (DEPTH + z2);
        return {
          x: x1,
          y: y1,
          z: z2,
          sx: width / 2 + x1 * f * scale,
          sy: height / 2 + y1 * f * scale,
          f,
          r: p.r,
        };
      });

      ctx.lineWidth = 0.7;
      for (let i = 0; i < projected.length; i++) {
        const a = projected[i];
        for (let j = i + 1; j < projected.length; j++) {
          const b = projected[j];
          const dx = a.x - b.x;
          const dy = a.y - b.y;
          const dz = a.z - b.z;
          const d = Math.sqrt(dx * dx + dy * dy + dz * dz);
          if (d > LINK) continue;
          const near = Math.min(a.f, b.f);
          const alpha = (1 - d / LINK) * 0.5 * near * near;
          ctx.strokeStyle = `rgba(178, 189, 200, ${alpha.toFixed(3)})`;
          ctx.beginPath();
          ctx.moveTo(a.sx, a.sy);
          ctx.lineTo(b.sx, b.sy);
          ctx.stroke();
        }
      }

      for (const p of projected) {
        const alpha = Math.min(1, 0.25 + 0.55 * p.f * p.f);
        ctx.fillStyle = `rgba(214, 222, 230, ${alpha.toFixed(3)})`;
        ctx.beginPath();
        ctx.arc(p.sx, p.sy, p.r * p.f, 0, Math.PI * 2);
        ctx.fill();
      }
    };

    const tick = (now: number) => {
      offset = now - start;
      draw(offset);
      frame = requestAnimationFrame(tick);
    };

    const play = () => {
      cancelAnimationFrame(frame);
      if (reducedMotion() || document.hidden) {
        draw(offset);
        return;
      }
      start = performance.now() - offset;
      frame = requestAnimationFrame(tick);
    };

    const observer = new ResizeObserver(resize);
    observer.observe(canvas);
    resize();
    play();

    const motion = window.matchMedia("(prefers-reduced-motion: reduce)");
    document.addEventListener("visibilitychange", play);
    motion.addEventListener("change", play);
    window.addEventListener("wmi-appearance", play);
    return () => {
      cancelAnimationFrame(frame);
      observer.disconnect();
      document.removeEventListener("visibilitychange", play);
      motion.removeEventListener("change", play);
      window.removeEventListener("wmi-appearance", play);
    };
  }, []);

  return <canvas ref={ref} className="auth-network" aria-hidden="true" />;
}
