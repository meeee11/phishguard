import { memo, useEffect, useRef } from 'react';

export type WarRoomPosture = 'calm' | 'elevated' | 'critical';
interface ShockWave { radius: number; maxRadius: number; alpha: number; accent: boolean }

const GRID_STEP = 36;
// 3 alpha buckets cut ~120 per-edge ctx.stroke() calls down to <= 6 batched calls per frame.
const LINK_BUCKETS = [
  { maxSqRatio: 0.28, alpha: 0.12 },
  { maxSqRatio: 0.62, alpha: 0.075 },
  { maxSqRatio: 1.0, alpha: 0.035 },
] as const;

export const WarRoomAmbientField = memo(function WarRoomAmbientField({
  posture, burstSeq, paused,
}: { posture: WarRoomPosture; burstSeq: number; paused: boolean }) {
  const canvasRef = useRef<HTMLCanvasElement>(null);
  const postureRef = useRef(posture);
  const shockwavesRef = useRef<ShockWave[]>([]);
  const prevBurstRef = useRef(burstSeq);

  useEffect(() => { postureRef.current = posture; }, [posture]);

  useEffect(() => {
    if (burstSeq === prevBurstRef.current) return;
    prevBurstRef.current = burstSeq;
    const el = canvasRef.current;
    if (!el) return;
    const maxRadius = Math.hypot(el.clientWidth || 1280, el.clientHeight || 720) * 0.56;
    shockwavesRef.current.push({ radius: 48, maxRadius, alpha: 0.44, accent: postureRef.current !== 'calm' });
    if (shockwavesRef.current.length > 4) shockwavesRef.current.shift();
  }, [burstSeq]);

  useEffect(() => {
    const canvas = canvasRef.current;
    if (!canvas || paused || typeof window === 'undefined' || window.matchMedia?.('(prefers-reduced-motion: reduce)').matches) return;
    let ctx: CanvasRenderingContext2D | null;
    try { ctx = canvas.getContext('2d'); } catch { return; }
    if (!ctx) return;

    const cs = window.getComputedStyle(canvas);
    const cssVar = (name: string, fb: string) => cs.getPropertyValue(name).trim() || fb;
    const sky = cssVar('--wr-sky', 'currentColor');
    const cyan = cssVar('--wr-cyan', sky);
    const postureColor: Record<WarRoomPosture, string> = {
      critical: cssVar('--wr-rose', sky), elevated: cssVar('--wr-amber', sky), calm: cssVar('--wr-emerald', cyan),
    };

    let width = 1280, height = 720;
    const resize = () => {
      width = Math.max(320, canvas.clientWidth || window.innerWidth || 1280);
      height = Math.max(240, canvas.clientHeight || window.innerHeight || 720);
      const dpr = Math.min(1.5, window.devicePixelRatio || 1);
      canvas.width = Math.round(width * dpr);
      canvas.height = Math.round(height * dpr);
      ctx.setTransform(dpr, 0, 0, dpr, 0, 0);
    };
    resize();

    let seed = 0x5f3759df;
    const rand = () => ((seed = (seed * 1664525 + 1013904223) >>> 0) / 4294967296);
    const randLane = (h: boolean) => (Math.floor(rand() * Math.max(4, Math.floor((h ? height : width) / GRID_STEP))) + 1) * GRID_STEP;

    const nodes = Array.from({ length: width >= 1400 ? 36 : 26 }, (_, i) => {
      const speed = 0.14 + rand() * 0.26, angle = rand() * Math.PI * 2;
      return { x: rand() * width, y: rand() * height, vx: Math.cos(angle) * speed, vy: Math.sin(angle) * speed, r: 1.2 + rand() * 1.6, accent: i % 4 === 0, phase: rand() * Math.PI * 2 };
    });
    const packets = Array.from({ length: 7 }, (_, i) => {
      const horizontal = i % 2 === 0;
      return { horizontal, lane: randLane(horizontal), pos: rand() * (horizontal ? width : height), speed: 1.5 + rand() * 2.1, len: 46 + rand() * 58, accent: i % 3 === 0 };
    });

    // Reusable flat coordinate buffers for batched edge drawing (zero per-frame GC churn).
    // Drive at 20fps via a visibility-gated timer + single rAF draw (avoids 120Hz empty rAF wakeups).
    const edgeBuckets: number[][] = Array.from({ length: 6 }, () => []);
    let rafId = 0, tickTimer = 0, stopped = false;
    const linkDist = 148, linkDistSq = linkDist * linkDist;
    const b0Sq = linkDistSq * LINK_BUCKETS[0].maxSqRatio;
    const b1Sq = linkDistSq * LINK_BUCKETS[1].maxSqRatio;

    const drawFrame = (now: number) => {
      rafId = 0;
      if (stopped || document.hidden) return;

      ctx.clearRect(0, 0, width, height);
      const accent = postureColor[postureRef.current];
      ctx.lineCap = 'round';

      for (const p of packets) {
        p.pos += p.speed * 1.5;
        if (p.pos > (p.horizontal ? width : height) + p.len) { p.pos = -p.len; p.lane = randLane(p.horizontal); }
        const color = p.accent ? accent : cyan;
        ctx.strokeStyle = color; ctx.lineWidth = 1.4; ctx.globalAlpha = 0.24;
        ctx.beginPath();
        if (p.horizontal) { ctx.moveTo(p.pos - p.len, p.lane); ctx.lineTo(p.pos, p.lane); }
        else { ctx.moveTo(p.lane, p.pos - p.len); ctx.lineTo(p.lane, p.pos); }
        ctx.stroke();
        ctx.fillStyle = color; ctx.globalAlpha = 0.62;
        ctx.beginPath(); ctx.arc(p.horizontal ? p.pos : p.lane, p.horizontal ? p.lane : p.pos, 1.7, 0, Math.PI * 2); ctx.fill();
      }

      for (const n of nodes) {
        const vx = n.vx * 1.5, vy = n.vy * 1.5;
        n.x = n.x + vx < -12 ? width + 12 : n.x + vx > width + 12 ? -12 : n.x + vx;
        n.y = n.y + vy < -12 ? height + 12 : n.y + vy > height + 12 ? -12 : n.y + vy;
      }

      for (let b = 0; b < 6; b++) edgeBuckets[b]!.length = 0;
      for (let i = 0; i < nodes.length; i++) {
        const a = nodes[i]!;
        for (let j = i + 1; j < nodes.length; j++) {
          const b = nodes[j]!;
          const dx = a.x - b.x, dy = a.y - b.y;
          const dSq = dx * dx + dy * dy;
          if (dSq < linkDistSq) {
            const tier = dSq < b0Sq ? 0 : dSq < b1Sq ? 1 : 2;
            const slot = (a.accent || b.accent ? 3 : 0) + tier;
            edgeBuckets[slot]!.push(a.x, a.y, b.x, b.y);
          }
        }
      }

      ctx.lineWidth = 0.8;
      for (let slot = 0; slot < 6; slot++) {
        const coords = edgeBuckets[slot]!;
        if (coords.length === 0) continue;
        ctx.strokeStyle = slot >= 3 ? accent : sky;
        ctx.globalAlpha = LINK_BUCKETS[slot % 3]!.alpha;
        ctx.beginPath();
        for (let k = 0; k < coords.length; k += 4) {
          ctx.moveTo(coords[k]!, coords[k + 1]!);
          ctx.lineTo(coords[k + 2]!, coords[k + 3]!);
        }
        ctx.stroke();
      }

      const tSec = now * 0.0018;
      for (const n of nodes) {
        ctx.fillStyle = n.accent ? accent : sky;
        ctx.globalAlpha = 0.16 + 0.24 * (0.55 + 0.45 * Math.sin(tSec + n.phase));
        ctx.beginPath(); ctx.arc(n.x, n.y, n.r, 0, Math.PI * 2); ctx.fill();
      }

      const waves = shockwavesRef.current;
      for (let i = waves.length - 1; i >= 0; i--) {
        const sw = waves[i]!;
        sw.radius += 14.2;
        sw.alpha = Math.max(0, 0.44 * (1 - sw.radius / sw.maxRadius));
        if (sw.radius >= sw.maxRadius || sw.alpha <= 0.01) { waves.splice(i, 1); continue; }
        ctx.strokeStyle = sw.accent ? accent : cyan; ctx.lineWidth = 1.6; ctx.globalAlpha = sw.alpha;
        ctx.beginPath(); ctx.arc(width * 0.5, height * 0.42, sw.radius, 0, Math.PI * 2); ctx.stroke();
      }
      ctx.globalAlpha = 1;
    };

    const scheduleFrame = () => {
      if (!stopped && !document.hidden && rafId === 0) {
        rafId = window.requestAnimationFrame(drawFrame);
      }
    };
    const startLoop = () => {
      if (stopped || document.hidden || tickTimer !== 0) return;
      scheduleFrame();
      tickTimer = window.setInterval(scheduleFrame, 50);
    };
    const stopLoop = () => {
      if (tickTimer !== 0) { window.clearInterval(tickTimer); tickTimer = 0; }
      if (rafId !== 0) { window.cancelAnimationFrame(rafId); rafId = 0; }
    };
    const onVis = () => {
      if (document.hidden) stopLoop();
      else startLoop();
    };

    startLoop();
    document.addEventListener('visibilitychange', onVis);
    const ro = typeof ResizeObserver !== 'undefined' ? new ResizeObserver(resize) : null;
    if (ro) ro.observe(canvas);
    else window.addEventListener('resize', resize);
    return () => {
      stopped = true;
      stopLoop();
      document.removeEventListener('visibilitychange', onVis);
      ro?.disconnect();
      window.removeEventListener('resize', resize);
    };
  }, [paused]);

  return (
    <div className="pointer-events-none absolute inset-0 z-0 overflow-hidden" aria-hidden="true">
      <canvas ref={canvasRef} className="h-full w-full opacity-90" />
      <div className="war-room-aura-orb absolute -top-24 left-1/2 h-72 w-[70%] -translate-x-1/2" />
      <div className="war-room-horizon-scan absolute inset-x-0 top-0 h-28" />
    </div>
  );
});
