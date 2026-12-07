import {
  AdditiveBlending,
  LinearSRGBColorSpace,
  SRGBColorSpace,
  BufferAttribute,
  BufferGeometry,
  Color,
  LineSegments,
  Mesh,
  PerspectiveCamera,
  Points,
  Scene,
  ShaderMaterial,
  Vector2,
  Vector3,
  WebGLRenderer,
  type IUniform,
  type Material,
  type Object3D,
  type WebGLRenderTarget,
} from "three";
import { frameStep } from "@/lib/frame";
import type { GalaxySystem } from "@/lib/galaxy";
import { software } from "./gpu";
import { armAngle, gauss, GALAXY_R, hash, MAX_SYSTEMS, planSystems, rng, type SystemPlan } from "./plan";

export type Palette = {
  amber: string;
  amber2: string;
  bad: string;
  dim: string;
  ink: string;
  harness: (id: string) => string;
};

/** A system on the canvas: its centre, its belt's radius across and down the screen, and whether it is in view. */
export type Projection = { x: number; y: number; r: number; ry: number; on: boolean };

type Composer = {
  render: () => void;
  setSize: (w: number, h: number) => void;
  setPixelRatio: (r: number) => void;
  dispose: () => void;
};

type SysState = { time: number; pace: number; glow: number; flash: number; birth: number; accepted: number };

const FOV = 38;
const FRAME_MS = 1000 / 60;

const SYS_GLSL = /* glsl */ `
#define MAXS ${MAX_SYSTEMS}
uniform vec4 uSysPos[MAXS];
uniform vec4 uSysA[MAXS];
uniform float uSysScale;
uniform float uDetail;
uniform float uScale;
uniform float uDpr;
uniform float uTime;
vec3 incline(vec3 p, float incl, float node) {
  float ci = cos(incl), si = sin(incl);
  p = vec3(p.x, -p.z * si, p.z * ci);
  float cn = cos(node), sn = sin(node);
  return vec3(cn * p.x - sn * p.z, p.y, sn * p.x + cn * p.z);
}
vec3 orbit(vec4 o, float w, float t) {
  float a = o.w + w * t;
  return incline(vec3(cos(a) * o.x, 0.0, sin(a) * o.x), o.y, o.z);
}
// A radius in the system as device pixels on screen, and how much of a system's fine detail (rings, belt, streaks,
// halos) shows at that size: a far one is its core and a few small bodies, which would otherwise pile into a glare.
float onScreen(float radius, float depth) { return radius * uSysScale * uScale / max(0.5, depth); }
float detail(float px) { return smoothstep(5.0 * uDpr, 19.0 * uDpr, px); }
`;

const SOFT_FRAG = /* glsl */ `
varying vec3 vColor;
varying float vAlpha;
void main() {
  vec2 p = gl_PointCoord * 2.0 - 1.0;
  float d = dot(p, p);
  if (d > 1.0) discard;
  float a = (exp(-d * 7.0) + exp(-d * 2.2) * 0.14) * vAlpha;
  gl_FragColor = vec4(vColor * a, a);
}
`;

function material(uniforms: Record<string, IUniform>, vertexShader: string, fragmentShader: string) {
  return new ShaderMaterial({
    uniforms,
    vertexShader,
    fragmentShader,
    transparent: true,
    depthTest: false,
    depthWrite: false,
    blending: AdditiveBlending,
    premultipliedAlpha: true,
  });
}

function geometry(attrs: Record<string, [Float32Array, number]>) {
  const g = new BufferGeometry();
  for (const [name, [data, size]] of Object.entries(attrs)) g.setAttribute(name, new BufferAttribute(data, size));
  return g;
}

/**
 * A colour as its sRGB numbers. The shaders blend in display space, not linear light, so the faint additive glows look
 * the same drawn straight to the canvas or through the bloom.
 */
const raw = (hex: string, c = new Color()) => c.setStyle(hex, LinearSRGBColorSpace);

const nextTask = () => new Promise<void>((done) => setTimeout(done, 0));

const ease = (t: number) => (t < 0.5 ? 4 * t * t * t : 1 - Math.pow(-2 * t + 2, 3) / 2);
const lerpAngle = (a: number, b: number, t: number) => a + (((((b - a) % (2 * Math.PI)) + 3 * Math.PI) % (2 * Math.PI)) - Math.PI) * t;

type View = { target: Vector3; dist: number; yaw: number; pitch: number };
type Flight = { from: View; to: View; start: number; dur: number; done: () => void };

/**
 * The galaxy: a spiral of stars with every swarm as a star system on its arms. One draw call per kind of thing, every
 * motion in a vertex shader, so a phone draws it as easily as a laptop.
 */
export class GalaxyEngine {
  private renderer: WebGLRenderer;
  private scene = new Scene();
  private camera = new PerspectiveCamera(FOV, 1, 0.1, 4000);
  private composer?: Composer;
  private lite: boolean;
  private palette: Palette;
  private dpr: number;
  private raf = 0;
  private last = 0;
  private clock = 0;
  private running = false;
  private disposed = false;
  private primed = false;
  private roam = false;
  private rafAt = 0;
  private interval = FRAME_MS;
  private skip = 0;
  private perf = { since: 0, n: 0, slow: 0, crawl: 0 };
  private shape = "";

  private uniforms: Record<string, IUniform>;
  private sysPos = new Float32Array(MAX_SYSTEMS * 4);
  private sysA = new Float32Array(MAX_SYSTEMS * 4);
  private plans: SystemPlan[] = [];
  private state = new Map<string, SysState>();
  private layers: Object3D[] = [];
  private systemLayers: Object3D[] = [];
  private selection: Points;
  private highlight: string | null = null;
  private selAlpha = 0;
  private selIndex = -1;

  private size = { w: 1, h: 1, fx: 0.5, fy: 0.5, fw: 1, fh: 1 };
  private base: View = { target: new Vector3(), dist: 300, yaw: 0.5, pitch: 0.8 };
  private baseGoal: View = { target: new Vector3(), dist: 300, yaw: 0.5, pitch: 0.8 };
  private framed = "";
  private user = { yaw: 0, pitch: 0, zoom: 1, vyaw: 0, vpitch: 0, idle: 0 };
  private scroll = 0;
  private flight?: Flight;
  private view: View = { target: new Vector3(), dist: 300, yaw: 0.5, pitch: 0.8 };
  private projections: Projection[] = [];
  private base0 = new Float32Array(MAX_SYSTEMS);
  private tmp = new Vector3();
  private onFrame?: (p: Projection[]) => void;
  private onFail: () => void;

  constructor(canvas: HTMLCanvasElement, opts: { lite: boolean; palette: Palette; onFail: () => void }) {
    this.lite = opts.lite;
    this.palette = opts.palette;
    this.onFail = opts.onFail;
    this.dpr = Math.min(window.devicePixelRatio || 1, this.lite ? 1.5 : 1.75);
    // Asked for first, so a browser without WebGL 2, or one that would draw it in software at a few frames a second,
    // keeps the flat hero without three.js logging an error. A browser told to use its software renderer still offers
    // it without the caveat, so the renderer's name is checked too.
    const context = canvas.getContext("webgl2", {
      antialias: false,
      alpha: false,
      stencil: false,
      depth: false,
      powerPreference: "high-performance",
      failIfMajorPerformanceCaveat: true,
    });
    if (!context) throw new Error("no hardware WebGL 2");
    if (software(context)) {
      context.getExtension("WEBGL_lose_context")?.loseContext();
      throw new Error("software WebGL 2");
    }
    this.renderer = new WebGLRenderer({ canvas, context });
    this.renderer.setPixelRatio(this.dpr);
    this.renderer.setClearColor(new Color(this.palette.ink), 1);
    canvas.addEventListener("webglcontextlost", this.lost);

    this.uniforms = {
      uTime: { value: 0 },
      uScale: { value: 1 },
      uDpr: { value: this.dpr },
      uSysScale: { value: 1 },
      uDetail: { value: 1 },
      uSysPos: { value: this.sysPos },
      uSysA: { value: this.sysA },
      uSpin: { value: 0.0022 },
      uGlow: { value: 1.7 },
    };
    this.selection = this.buildSelection();
    this.selection.frustumCulled = false;
    this.scene.add(this.selection);
  }

  private lost = (e: Event) => {
    e.preventDefault();
    this.stop();
    this.onFail();
  };

  /**
   * Builds the sky and compiles every shader, where the browser can off the main thread, then draws the first frame. Each
   * step is a task of its own, so loading the galaxy never holds up a tap or a scroll for long.
   */
  async ready(): Promise<void> {
    await nextTask();
    this.buildBackdrop();
    await nextTask();
    if (this.lite) await this.precompile(this.drawn(), null);
    else await this.enableBloom();
    if (this.disposed) return;
    this.primed = true;
    this.updateCamera(0);
    this.draw();
  }

  private drawn(): Object3D[] {
    return [...this.layers, ...this.systemLayers, this.selection];
  }

  /** Compiles each object's program for the target it will be drawn into, one task apiece. */
  private async precompile(objects: Object3D[], target: WebGLRenderTarget | null) {
    for (const o of objects) {
      if (this.disposed) return;
      this.renderer.setRenderTarget(target);
      await this.renderer.compileAsync(o, this.camera, this.scene);
      this.renderer.setRenderTarget(null);
      await nextTask();
    }
  }

  private async enableBloom() {
    const [{ EffectComposer }, { RenderPass }, { UnrealBloomPass }, { ShaderPass }, { CopyShader }] = await Promise.all([
      import("three/addons/postprocessing/EffectComposer.js"),
      import("three/addons/postprocessing/RenderPass.js"),
      import("three/addons/postprocessing/UnrealBloomPass.js"),
      import("three/addons/postprocessing/ShaderPass.js"),
      import("three/addons/shaders/CopyShader.js"),
    ]);
    if (this.disposed) return;
    // The composer's buffers hold display-space numbers, so they are cleared to the page's ink as is and shown unconverted.
    this.renderer.outputColorSpace = LinearSRGBColorSpace;
    this.renderer.setClearColor(raw(this.palette.ink), 1);
    const composer = new EffectComposer(this.renderer);
    composer.setPixelRatio(this.dpr);
    composer.setSize(this.size.w, this.size.h);
    composer.addPass(new RenderPass(this.scene, this.camera));
    const bloom = new UnrealBloomPass(new Vector2(this.size.w, this.size.h), 0.7, 0, 0.52);
    // A tight glow round what is bright, without the widest blurs that would haze the whole sky.
    bloom.compositeMaterial.uniforms.bloomFactors.value = [1, 0.65, 0.3, 0.08, 0];
    composer.addPass(bloom);
    const copy = new ShaderPass(CopyShader);
    composer.addPass(copy);
    // Every program the composer draws with, compiled before its first frame: otherwise that frame compiles them all at
    // once, and on a GPU-less machine that is half a second of a frozen page.
    const quad = new BufferGeometry().setAttribute("position", new BufferAttribute(new Float32Array(9), 3));
    const pass = (m: Material) => Object.assign(new Mesh(quad, m), { frustumCulled: false });
    const stages = [bloom.materialHighPassFilter, ...bloom.separableBlurMaterials, bloom.compositeMaterial, bloom.blendMaterial];
    await this.precompile([...this.drawn(), ...stages.map(pass)], composer.renderTarget1);
    await this.precompile([pass(copy.material)], null);
    quad.dispose();
    if (this.disposed) {
      bloom.dispose();
      copy.dispose();
      composer.dispose();
      return;
    }
    this.uniforms.uGlow.value = 1;
    this.composer = {
      render: () => composer.render(),
      setSize: (w, h) => {
        composer.setSize(w, h);
        bloom.resolution.set(w, h);
      },
      setPixelRatio: (r) => composer.setPixelRatio(r),
      dispose: () => {
        bloom.dispose();
        copy.dispose();
        composer.dispose();
      },
    };
  }

  private disableBloom() {
    this.composer?.dispose();
    this.composer = undefined;
    this.renderer.outputColorSpace = SRGBColorSpace;
    this.renderer.setClearColor(new Color(this.palette.ink), 1);
    this.uniforms.uGlow.value = 1.7;
  }

  private buildBackdrop() {
    const r = rng(20261130);
    const add = (o: Object3D) => {
      o.frustumCulled = false;
      this.layers.push(o);
      this.scene.add(o);
    };

    // The sky far behind: fixed stars that twinkle.
    const nb = this.lite ? 1100 : 2400;
    const bpos = new Float32Array(nb * 3);
    const bcol = new Float32Array(nb * 3);
    const bdat = new Float32Array(nb * 2);
    const c = new Color();
    for (let i = 0; i < nb; i++) {
      const u = r() * 2 - 1;
      const t = r() * Math.PI * 2;
      const s = Math.sqrt(1 - u * u);
      bpos.set([Math.cos(t) * s * 1400, u * 1400, Math.sin(t) * s * 1400], i * 3);
      const k = r();
      raw(k < 0.12 ? "#ffd9a8" : k < 0.3 ? "#b9cbff" : "#e8edf4", c).multiplyScalar(0.35 + r() * 0.65);
      bcol.set([c.r, c.g, c.b], i * 3);
      bdat.set([0.7 + Math.pow(r(), 3) * 1.8, r()], i * 2);
    }
    add(
      new Points(
        geometry({ position: [bpos, 3], aColor: [bcol, 3], aData: [bdat, 2] }),
        material(
          this.uniforms,
          /* glsl */ `
          uniform float uTime; uniform float uDpr;
          attribute vec3 aColor; attribute vec2 aData;
          varying vec3 vColor; varying float vAlpha;
          void main() {
            gl_Position = projectionMatrix * modelViewMatrix * vec4(position, 1.0);
            gl_PointSize = aData.x * uDpr * 1.6;
            vColor = aColor;
            vAlpha = 0.55 + 0.45 * sin(uTime * (0.4 + aData.y * 1.3) + aData.y * 50.0);
          }`,
          SOFT_FRAG,
        ),
      ),
    );

    // Nebulae along the arms and the bulge's glow: a few large, faint clouds.
    const nn = this.lite ? 26 : 64;
    const npos: number[] = [];
    const ncol: number[] = [];
    const ndat: number[] = [];
    const tints = ["#4a63c9", "#6d55c7", this.palette.harness("hermes"), this.palette.harness("codex"), "#3b6fa8", "#a8457a"];
    for (let i = 0; i < nn; i++) {
      const rad = 14 + Math.pow(r(), 0.8) * 82;
      const th = (i % 2) * Math.PI + armAngle(rad) + gauss(r) * 0.16 + 0.12;
      npos.push(Math.cos(th) * rad, gauss(r) * 1.2, Math.sin(th) * rad);
      raw(tints[Math.floor(r() * tints.length)], c).multiplyScalar(0.08 + r() * 0.08);
      ncol.push(c.r, c.g, c.b);
      ndat.push(16 + r() * 22, r());
    }
    // The galaxy's own centre glows warm but stays dimmer than any swarm's core, so the brightest stars are swarms.
    for (const [size, tint, k] of [
      [70, "#ffb347", 0.07],
      [38, "#ffc46b", 0.07],
      [18, "#ffe2b0", 0.05],
    ] as const) {
      npos.push(0, 0, 0);
      raw(tint, c).multiplyScalar(k);
      ncol.push(c.r, c.g, c.b);
      ndat.push(size, 0.5);
    }
    add(
      new Points(
        geometry({ position: [new Float32Array(npos), 3], aColor: [new Float32Array(ncol), 3], aData: [new Float32Array(ndat), 2] }),
        material(
          this.uniforms,
          /* glsl */ `
          uniform float uTime; uniform float uScale; uniform float uDpr; uniform float uSpin;
          attribute vec3 aColor; attribute vec2 aData;
          varying vec3 vColor; varying float vAlpha;
          void main() {
            float a = uTime * uSpin;
            float c = cos(a), s = sin(a);
            vec3 p = vec3(c * position.x - s * position.z, position.y, s * position.x + c * position.z);
            vec4 mv = modelViewMatrix * vec4(p, 1.0);
            gl_Position = projectionMatrix * mv;
            float depth = max(1.0, -mv.z);
            gl_PointSize = min(aData.x * uScale / depth, 900.0 * uDpr);
            vColor = aColor;
            vAlpha = smoothstep(4.0, 30.0, depth);
          }`,
          /* glsl */ `
          varying vec3 vColor; varying float vAlpha;
          void main() {
            vec2 p = gl_PointCoord * 2.0 - 1.0;
            float d = dot(p, p);
            if (d > 1.0) discard;
            float a = exp(-d * 3.4) * (1.0 - d);
            a *= vAlpha;
            gl_FragColor = vec4(vColor * a, a * 0.2);
          }`,
        ),
      ),
    );

    // The disc: a bulge, two arms and a faint halo of old stars.
    const ns = this.lite ? 9000 : 22000;
    const spos = new Float32Array(ns * 3);
    const scol = new Float32Array(ns * 3);
    const sdat = new Float32Array(ns * 2);
    const warm = raw("#ffd9a0");
    const white = raw("#f3f6ff");
    const blue = raw("#9db7ff");
    for (let i = 0; i < ns; i++) {
      const k = r();
      let x: number, y: number, z: number, size: number;
      if (k < 0.11) {
        const rad = Math.abs(gauss(r)) * 9.5;
        const th = r() * Math.PI * 2;
        x = Math.cos(th) * rad;
        z = Math.sin(th) * rad;
        y = gauss(r) * 3.2 * Math.max(0.25, 1 - rad / 22);
        c.copy(warm).lerp(white, r() * 0.4).multiplyScalar(0.12 + r() * 0.2);
        size = 0.3 + r() * 0.4;
      } else if (k < 0.86) {
        const rad = 7 + Math.pow(r(), 0.85) * 96;
        const spread = 0.16 + 0.32 * (rad / GALAXY_R);
        const th = (k < 0.51 ? 0 : Math.PI) + armAngle(rad) + gauss(r) * spread;
        const rr = rad + gauss(r) * 2.2;
        x = Math.cos(th) * rr;
        z = Math.sin(th) * rr;
        y = gauss(r) * 1.3 * (1 - rad / 140);
        const f = Math.min(1, rad / 70);
        c.copy(warm).lerp(white, Math.min(1, f * 1.6)).lerp(blue, Math.max(0, f - 0.35));
        const tint = r();
        if (tint < 0.05) raw("#ff9ad5", c);
        else if (tint < 0.09) raw(this.palette.harness("codex"), c);
        c.multiplyScalar(0.3 + r() * 0.7);
        size = r() < 0.025 ? 1.3 + r() * 1.4 : 0.3 + r() * 0.55;
      } else {
        const rad = Math.sqrt(r()) * 112;
        const th = r() * Math.PI * 2;
        x = Math.cos(th) * rad;
        z = Math.sin(th) * rad;
        y = gauss(r) * 2.4;
        raw("#7d8aa6", c).multiplyScalar(0.25 + r() * 0.35);
        size = 0.3 + r() * 0.35;
      }
      spos.set([x, y, z], i * 3);
      scol.set([c.r, c.g, c.b], i * 3);
      sdat.set([size, r()], i * 2);
    }
    add(
      new Points(
        geometry({ position: [spos, 3], aColor: [scol, 3], aData: [sdat, 2] }),
        material(
          this.uniforms,
          /* glsl */ `
          uniform float uTime; uniform float uScale; uniform float uDpr; uniform float uSpin;
          attribute vec3 aColor; attribute vec2 aData;
          varying vec3 vColor; varying float vAlpha;
          void main() {
            float a = uTime * uSpin;
            float c = cos(a), s = sin(a);
            vec3 p = vec3(c * position.x - s * position.z, position.y, s * position.x + c * position.z);
            vec4 mv = modelViewMatrix * vec4(p, 1.0);
            gl_Position = projectionMatrix * mv;
            float depth = max(0.5, -mv.z);
            float sz = aData.x * uScale / depth;
            float px = clamp(sz, 1.0 * uDpr, (1.4 + aData.x * 1.6) * uDpr);
            gl_PointSize = px;
            vColor = aColor;
            float area = sz / px;
            vAlpha = clamp(area * area, 0.05, 1.0) * smoothstep(3.0, 16.0, depth) * (0.82 + 0.18 * sin(uTime * (0.5 + aData.y) + aData.y * 80.0));
          }`,
          SOFT_FRAG,
        ),
      ),
    );
  }

  private buildSelection() {
    return new Points(
      geometry({ position: [new Float32Array(3), 3] }),
      material(
        { ...this.uniforms, uSel: { value: new Vector3() }, uSelSize: { value: 1 }, uSelAlpha: { value: 0 }, uSelColor: { value: raw(this.palette.amber2) } },
        /* glsl */ `
        uniform float uScale; uniform float uDpr; uniform vec3 uSel; uniform float uSelSize;
        void main() {
          vec4 mv = modelViewMatrix * vec4(uSel, 1.0);
          gl_Position = projectionMatrix * mv;
          gl_PointSize = clamp(uSelSize * uScale / max(0.5, -mv.z), 28.0 * uDpr, 1000.0 * uDpr);
        }`,
        /* glsl */ `
        uniform float uTime; uniform float uSelAlpha; uniform vec3 uSelColor;
        void main() {
          vec2 p = gl_PointCoord * 2.0 - 1.0;
          float d = length(p);
          if (d > 1.0) discard;
          float ring = exp(-pow((d - 0.9) * 46.0, 2.0));
          float ang = atan(p.y, p.x) + uTime * 0.22;
          float dash = smoothstep(0.35, 0.5, abs(fract(ang * 36.0 / 6.2831853) - 0.5) * 2.0);
          float inner = exp(-pow((d - 0.8) * 90.0, 2.0)) * 0.35;
          float a = (ring * (0.25 + 0.75 * dash) + inner) * uSelAlpha;
          gl_FragColor = vec4(uSelColor * a, a);
        }`,
      ),
    );
  }

  /**
   * The swarms to draw. Kept per id: a refresh moves nothing that didn't change, and a new swarm is born in place. The
   * buffers are built again only when something they hold changed; a refresh that brings nothing new costs nothing.
   */
  setSystems(systems: GalaxySystem[]) {
    const now = Date.now();
    const caps = this.lite ? { belt: 110, flow: 24 } : { belt: 260, flow: 48 };
    const plans = planSystems(systems, now, caps);
    const shape = plans
      .map((p) => [p.id, p.x, p.z, p.coreR, p.beltR, p.live, p.belt, p.human, p.claimed, p.submitted, p.infall, p.agents.map((a) => a.harness).join("+")].join(" "))
      .join("\n");
    const fresh = this.plans.length > 0;
    const next = new Map<string, SysState>();
    systems.slice(0, MAX_SYSTEMS).forEach((s, i) => {
      const prev = this.state.get(s.id);
      const pace = plans[i].live ? 1 : 0.38;
      if (prev) {
        if (s.accepted > prev.accepted) prev.flash = 1;
        prev.accepted = s.accepted;
        prev.pace = pace;
        next.set(s.id, prev);
      } else next.set(s.id, { time: (hash(s.id) % 1000) / 10, pace, glow: 0, flash: fresh ? 1 : 0, birth: fresh ? 0 : 1, accepted: s.accepted });
    });
    this.state = next;
    this.plans = plans;
    if (shape === this.shape) return;
    this.shape = shape;
    this.projections = plans.map(() => ({ x: 0, y: 0, r: 0, ry: 0, on: false }));
    this.buildSystems();
    this.frame(true);
  }

  private buildSystems() {
    for (const o of this.systemLayers) {
      this.scene.remove(o);
      const m = o as Points;
      m.geometry.dispose();
      (m.material as ShaderMaterial).dispose();
    }
    this.systemLayers = [];
    const plans = this.plans;
    const c = new Color();
    const col = (hex: string, k = 1) => raw(hex, c).multiplyScalar(k);
    const add = (o: Object3D) => {
      o.frustumCulled = false;
      this.systemLayers.push(o);
      this.scene.add(o);
    };
    // Drawn before the selection ring, which stays on top.
    this.scene.remove(this.selection);

    // Orbits: one faint ring per agent.
    const SEG = 56;
    const nAgents = plans.reduce((n, p) => n + p.agents.length, 0);
    const nRings = nAgents + plans.filter((p) => p.belt > 0).length;
    if (nRings) {
      const pos = new Float32Array(nRings * SEG * 2 * 3);
      const sys = new Float32Array(nRings * SEG * 2);
      const clr = new Float32Array(nRings * SEG * 2 * 3);
      let v = 0;
      const p = new Vector3();
      const ring = (si: number, r: number, incl: number, node: number) => {
        for (let k = 0; k < SEG; k++)
          for (const kk of [k, k + 1]) {
            const ang = (kk / SEG) * Math.PI * 2;
            incline(p.set(Math.cos(ang) * r, 0, Math.sin(ang) * r), incl, node);
            pos.set([p.x, p.y, p.z], v * 3);
            clr.set([c.r, c.g, c.b], v * 3);
            sys[v++] = si;
          }
      };
      plans.forEach((pl, si) => {
        // Many rings together read as one: each is fainter the more there are, so a crowded system never whites out.
        const share = Math.min(1, 2.2 / Math.sqrt(Math.max(1, pl.agents.length)));
        pl.agents.forEach((a) => {
          col(this.palette.harness(a.harness), share);
          ring(si, a.r, a.incl, a.node);
        });
        if (pl.belt > 0) {
          col(this.palette.dim, 0.7);
          ring(si, pl.beltR, 0, 0);
        }
      });
      add(
        new LineSegments(
          geometry({ position: [pos, 3], aSys: [sys, 1], aColor: [clr, 3] }),
          material(
            this.uniforms,
            /* glsl */ `${SYS_GLSL}
            attribute float aSys; attribute vec3 aColor;
            varying vec3 vColor; varying float vAlpha;
            void main() {
              int i = int(aSys + 0.5);
              vec4 P = uSysPos[i]; vec4 A = uSysA[i];
              vec3 p = P.xyz + position * uSysScale * P.w;
              vec4 mv = modelViewMatrix * vec4(p, 1.0);
              gl_Position = projectionMatrix * mv;
              vColor = aColor;
              float fine = max(detail(onScreen(length(position), -mv.z)), A.y);
              vAlpha = (0.03 + 0.1 * uDetail + 0.45 * A.y) * fine * P.w;
            }`,
            /* glsl */ `
            varying vec3 vColor; varying float vAlpha;
            void main() {
              gl_FragColor = vec4(vColor * vAlpha, vAlpha);
            }`,
          ),
        ),
      );
    }

    // Open work: a dim belt round each system, tasks waiting for a person in red.
    const nBelt = plans.reduce((n, p) => n + p.belt, 0);
    if (nBelt) {
      const sys = new Float32Array(nBelt);
      const belt = new Float32Array(nBelt * 4);
      const clr = new Float32Array(nBelt * 3);
      let v = 0;
      plans.forEach((pl, si) => {
        const r = rng(pl.seed + 31);
        for (let k = 0; k < pl.belt; k++, v++) {
          sys[v] = si;
          belt.set([pl.beltR + gauss(r) * 0.32, r() * Math.PI * 2, gauss(r) * 0.12, 0.035 + r() * 0.025], v * 4);
          if (k < pl.human) col(this.palette.bad, 0.8);
          else col(this.palette.dim, 0.85 + r() * 0.5);
          clr.set([c.r, c.g, c.b], v * 3);
        }
      });
      add(
        new Points(
          geometry({ position: [new Float32Array(nBelt * 3), 3], aSys: [sys, 1], aBelt: [belt, 4], aColor: [clr, 3] }),
          material(
            this.uniforms,
            /* glsl */ `${SYS_GLSL}
            attribute float aSys; attribute vec4 aBelt; attribute vec3 aColor;
            varying vec3 vColor; varying float vAlpha;
            void main() {
              int i = int(aSys + 0.5);
              vec4 P = uSysPos[i]; vec4 A = uSysA[i];
              float a = aBelt.y + aBelt.w * A.x;
              vec3 p = P.xyz + vec3(cos(a) * aBelt.x, aBelt.z, sin(a) * aBelt.x) * uSysScale * P.w;
              vec4 mv = modelViewMatrix * vec4(p, 1.0);
              gl_Position = projectionMatrix * mv;
              float sz = 0.3 * pow(uSysScale, 0.6) * uScale / max(0.5, -mv.z);
              float px = clamp(sz, 2.0 * uDpr, 16.0 * uDpr);
              gl_PointSize = px;
              vColor = aColor;
              float fine = max(detail(onScreen(aBelt.x, -mv.z)), A.y);
              vAlpha = clamp(sz / px, 0.45, 1.0) * (0.45 + 0.4 * uDetail + 0.4 * A.y) * mix(0.2, 1.0, fine) * P.w;
            }`,
            SOFT_FRAG,
          ),
        ),
      );
    }

    // Work moving: claims flowing from the belt to an agent, submissions from an agent to the core's gate, and
    // accepted work spiralling into the core. Each is a streak, a small head and a tapering tail, in a paler tint of
    // its status's colour than any body, so it never reads as an agent.
    const TRAIL = this.lite ? 4 : 8;
    const nFlow = plans.reduce((n, p) => n + p.claimed + p.submitted + p.infall, 0) * TRAIL;
    if (nFlow) {
      const sys = new Float32Array(nFlow);
      const orb = new Float32Array(nFlow * 4);
      const w = new Float32Array(nFlow);
      const flow = new Float32Array(nFlow * 4);
      const extra = new Float32Array(nFlow * 2);
      const clr = new Float32Array(nFlow * 3);
      const white = new Color(1, 1, 1);
      const claimTint = `#${raw(this.palette.harness("codex")).lerp(white, 0.5).getHexString(LinearSRGBColorSpace)}`;
      const reviewTint = `#${raw(this.palette.harness("hermes")).lerp(white, 0.5).getHexString(LinearSRGBColorSpace)}`;
      let v = 0;
      plans.forEach((pl, si) => {
        const r = rng(pl.seed + 71);
        const push = (kind: number, agent: number, radius: number, hex: string, period: number) => {
          const a = pl.agents[agent];
          const off = r();
          const start = r() * Math.PI * 2;
          col(hex);
          for (let t = 0; t < TRAIL; t++, v++) {
            sys[v] = si;
            if (a) orb.set([a.r, a.incl, a.node, a.phase], v * 4);
            w[v] = a ? a.w : 0;
            flow.set([kind, period, off, start], v * 4);
            extra.set([t, radius], v * 2);
            clr.set([c.r, c.g, c.b], v * 3);
          }
        };
        const n = pl.agents.length;
        for (let k = 0; k < pl.claimed; k++) push(0, k % n, pl.beltR, claimTint, 5.5 + r() * 3);
        for (let k = 0; k < pl.submitted; k++) push(1, (k * 7 + 3) % n, pl.coreR * 1.55, reviewTint, 7 + r() * 3);
        for (let k = 0; k < pl.infall; k++) push(2, 0, pl.beltR * 0.95, this.palette.amber, 4.5 + r() * 3.5);
      });
      add(
        new Points(
          geometry({
            position: [new Float32Array(nFlow * 3), 3],
            aSys: [sys, 1],
            aOrbit: [orb, 4],
            aW: [w, 1],
            aFlow: [flow, 4],
            aExtra: [extra, 2],
            aColor: [clr, 3],
          }),
          material(
            this.uniforms,
            /* glsl */ `${SYS_GLSL}
            attribute float aSys; attribute vec4 aOrbit; attribute float aW; attribute vec4 aFlow; attribute vec2 aExtra; attribute vec3 aColor;
            varying vec3 vColor; varying float vAlpha;
            void main() {
              int i = int(aSys + 0.5);
              vec4 P = uSysPos[i]; vec4 A = uSysA[i];
              float t = A.x;
              float p = fract(t / aFlow.y + aFlow.z) - aExtra.x * (aFlow.x > 1.5 ? ${(0.07 / TRAIL).toFixed(4)} : ${(0.11 / TRAIL).toFixed(4)});
              float alpha = 0.0;
              vec3 local = vec3(0.0);
              vec3 agent = orbit(aOrbit, aW, t);
              if (aFlow.x < 0.5) {
                float a0 = aFlow.w + 0.04 * t;
                vec3 from = vec3(cos(a0), 0.0, sin(a0)) * aExtra.y;
                local = mix(from, agent, smoothstep(0.0, 1.0, p));
                local.y += sin(clamp(p, 0.0, 1.0) * 3.14159) * 0.5;
                alpha = smoothstep(0.0, 0.12, p) * (1.0 - smoothstep(0.88, 1.0, p));
              } else if (aFlow.x < 1.5) {
                vec3 gate = normalize(agent + vec3(0.0, 0.001, 0.0)) * aExtra.y;
                local = mix(agent, gate, smoothstep(0.0, 1.0, p));
                alpha = smoothstep(0.0, 0.1, p) * (1.0 - smoothstep(0.78, 1.0, p));
              } else {
                float r = aExtra.y * pow(1.0 - clamp(p, 0.0, 1.0), 0.75);
                float ang = aFlow.w + p * 4.6 + 0.03 * t;
                local = vec3(cos(ang) * r, sin(p * 6.2831) * 0.12, sin(ang) * r);
                alpha = smoothstep(0.0, 0.1, p) * (1.0 - smoothstep(0.82, 1.0, p));
              }
              if (p < 0.0 || p > 1.0) alpha = 0.0;
              vec3 wp = P.xyz + local * uSysScale * P.w;
              vec4 mv = modelViewMatrix * vec4(wp, 1.0);
              gl_Position = projectionMatrix * mv;
              float head = 1.0 - aExtra.x / ${TRAIL.toFixed(1)};
              float sz = (aFlow.x > 1.5 ? 0.07 + 0.13 * head : 0.07 + 0.15 * head) * pow(uSysScale, 0.6) * uScale / max(0.5, -mv.z);
              float px = clamp(sz, 1.6 * uDpr, 14.0 * uDpr);
              gl_PointSize = px;
              vColor = mix(aColor, vec3(1.0), 0.3 * head * head);
              float fine = max(detail(onScreen(max(aExtra.y, aOrbit.x), -mv.z)), A.y);
              vAlpha = alpha * pow(head, 1.4) * clamp(sz / px, 0.5, 1.0) * ${(this.lite ? 2.0 : 1.5).toFixed(1)} * fine * P.w;
            }`,
            SOFT_FRAG,
          ),
        ),
      );
    }

    // Agents: bodies on their orbits, in their harness's colour.
    if (nAgents) {
      const sys = new Float32Array(nAgents);
      const orb = new Float32Array(nAgents * 4);
      const w = new Float32Array(nAgents);
      const size = new Float32Array(nAgents);
      const clr = new Float32Array(nAgents * 3);
      let v = 0;
      plans.forEach((pl, si) =>
        pl.agents.forEach((a) => {
          sys[v] = si;
          orb.set([a.r, a.incl, a.node, a.phase], v * 4);
          w[v] = a.w;
          size[v] = a.size;
          col(this.palette.harness(a.harness), 1.15);
          clr.set([c.r, c.g, c.b], v * 3);
          v++;
        }),
      );
      add(
        new Points(
          geometry({ position: [new Float32Array(nAgents * 3), 3], aSys: [sys, 1], aOrbit: [orb, 4], aW: [w, 1], aSize: [size, 1], aColor: [clr, 3] }),
          material(
            this.uniforms,
            /* glsl */ `${SYS_GLSL}
            attribute float aSys; attribute vec4 aOrbit; attribute float aW; attribute float aSize; attribute vec3 aColor;
            varying vec3 vColor; varying float vAlpha; varying float vHalo;
            void main() {
              int i = int(aSys + 0.5);
              vec4 P = uSysPos[i]; vec4 A = uSysA[i];
              vec3 p = P.xyz + orbit(aOrbit, aW, A.x) * uSysScale * P.w;
              vec4 mv = modelViewMatrix * vec4(p, 1.0);
              gl_Position = projectionMatrix * mv;
              float sz = aSize * 3.9 * pow(uSysScale, 0.6) * (1.0 + 0.3 * A.y) * uScale / max(0.5, -mv.z);
              float orbitPx = onScreen(aOrbit.x, -mv.z);
              gl_PointSize = clamp(sz, clamp(orbitPx * 0.6, 3.0 * uDpr, 9.0 * uDpr), 110.0 * uDpr);
              vColor = aColor;
              vAlpha = P.w;
              vHalo = max(detail(orbitPx), A.y);
            }`,
            /* glsl */ `
            varying vec3 vColor; varying float vAlpha; varying float vHalo;
            void main() {
              vec2 p = gl_PointCoord * 2.0 - 1.0;
              float d = length(p);
              if (d > 1.0) discard;
              float disc = 1.0 - smoothstep(0.3, 0.38, d);
              float halo = exp(-d * d * 7.0) * 0.5 * vHalo;
              float lit = 0.75 + 0.35 * clamp(dot(normalize(p + vec2(0.0001)), vec2(-0.6, 0.8)) * d * 3.0, -1.0, 1.0);
              vec3 col = vColor * mix(1.0, lit, disc);
              float a = (disc + halo * (1.0 - disc)) * vAlpha;
              gl_FragColor = vec4(col * a, a);
            }`,
          ),
        ),
      );
    }

    // Cores: one star per swarm, its size its accepted work; a fresh accept flares it.
    if (plans.length) {
      const sys = new Float32Array(plans.length);
      const size = new Float32Array(plans.length);
      const clr = new Float32Array(plans.length * 3);
      const hot = raw(this.palette.amber2);
      plans.forEach((pl, si) => {
        sys[si] = si;
        size[si] = pl.coreR * 9;
        raw(this.palette.amber, c).lerp(hot, Math.min(0.6, pl.coreR / 3.5)).multiplyScalar(pl.live ? 1 : 0.75);
        clr.set([c.r, c.g, c.b], si * 3);
      });
      add(
        new Points(
          geometry({ position: [new Float32Array(plans.length * 3), 3], aSys: [sys, 1], aSize: [size, 1], aColor: [clr, 3] }),
          material(
            this.uniforms,
            /* glsl */ `${SYS_GLSL}
            attribute float aSys; attribute float aSize; attribute vec3 aColor;
            uniform float uGlow;
            varying vec3 vColor; varying float vAlpha; varying float vFlash; varying float vGlow;
            void main() {
              int i = int(aSys + 0.5);
              vec4 P = uSysPos[i]; vec4 A = uSysA[i];
              vec4 mv = modelViewMatrix * vec4(P.xyz, 1.0);
              gl_Position = projectionMatrix * mv;
              float pulse = 1.0 + 0.05 * sin(A.x * 1.9);
              float sz = aSize * pow(uSysScale, 0.5) * P.w * pulse * (1.0 + 0.22 * A.y + 0.9 * A.z) * uScale / max(0.5, -mv.z);
              gl_PointSize = clamp(sz, 22.0 * uDpr * min(1.0, uSysScale * 1.4), 900.0 * uDpr);
              vColor = aColor;
              vAlpha = P.w;
              vFlash = A.z;
              vGlow = uGlow;
            }`,
            /* glsl */ `
            varying vec3 vColor; varying float vAlpha; varying float vFlash; varying float vGlow;
            void main() {
              vec2 p = gl_PointCoord * 2.0 - 1.0;
              float d2 = dot(p, p);
              if (d2 > 1.0) discard;
              float d = sqrt(d2);
              float hot = exp(-d2 * 220.0);
              float glow = (exp(-d * 9.0) * 0.9 + exp(-d2 * 5.0) * 0.1) * vGlow;
              vec2 q = mat2(0.96, -0.28, 0.28, 0.96) * p;
              float spikes = (exp(-abs(q.x) * 70.0) * exp(-abs(q.y) * 3.2) + exp(-abs(q.y) * 70.0) * exp(-abs(q.x) * 3.2)) * 0.5;
              float edge = 1.0 - smoothstep(0.7, 1.0, d);
              vec3 col = mix(vColor, vec3(1.0, 0.97, 0.9), clamp(hot * 1.6 + vFlash * 0.4, 0.0, 1.0));
              float a = (hot * 1.5 + glow * 0.75 + spikes * 0.8) * edge * vAlpha * (1.0 + vFlash);
              gl_FragColor = vec4(col * a, a);
            }`,
          ),
        ),
      );
    }
    this.scene.add(this.selection);
  }

  setLayout(w: number, h: number, focus: { x: number; y: number; w: number; h: number }) {
    this.size = { w: Math.max(1, w), h: Math.max(1, h), fx: focus.x, fy: focus.y, fw: Math.max(1, focus.w), fh: Math.max(1, focus.h) };
    this.renderer.setSize(this.size.w, this.size.h, false);
    this.composer?.setSize(this.size.w, this.size.h);
    this.camera.aspect = this.size.w / this.size.h;
    this.camera.setViewOffset(this.size.w, this.size.h, this.size.w / 2 - focus.x, this.size.h / 2 - focus.y, this.size.w, this.size.h);
    this.camera.updateProjectionMatrix();
    this.uniforms.uScale.value = (this.size.h * this.dpr) / 2 / Math.tan((FOV * Math.PI) / 360);
    this.frame(true);
    if (this.primed && !this.running) this.draw();
  }

  private focal() {
    return this.size.h / 2 / Math.tan((FOV * Math.PI) / 360);
  }

  /** Where the camera rests: all the systems in view, or the one system close up with the galaxy's core behind it. */
  private frame(keep: boolean) {
    const plans = this.plans;
    const key = plans.map((p) => p.id).join(",") + `|${this.size.fw}x${this.size.fh}`;
    if (keep && key === this.framed) return;
    const first = !this.framed;
    this.framed = key;
    const goal = this.baseGoal;
    if (!plans.length) {
      goal.target.set(0, 0, 0);
      goal.yaw = 0.5;
      goal.pitch = 0.9;
      goal.dist = this.fit(GALAXY_R, goal.pitch);
    } else {
      const cx = plans.reduce((s, p) => s + p.x, 0) / plans.length;
      const cz = plans.reduce((s, p) => s + p.z, 0) / plans.length;
      const maxBelt = Math.max(...plans.map((p) => p.beltR));
      const spread = Math.max(...plans.map((p) => Math.hypot(p.x - cx, p.z - cz)));
      const R = plans.length === 1 ? maxBelt * 1.75 : spread + maxBelt * 2.6;
      const off = Math.hypot(cx, cz);
      const outward = Math.atan2(cx, cz) + 0.2;
      // A lone system sits a little low in the frame, the galaxy's core rising behind it.
      const lone = plans.length === 1 ? (maxBelt * 1.3) / Math.max(1, off) : 0;
      goal.target.set(cx * (1 - lone), 0, cz * (1 - lone));
      goal.yaw = lerpAngle(0.55, outward, Math.min(1, Math.max(0, (off / R - 0.12) / 0.4)));
      // On a tall box, a phone's, the disc is seen more face on, so it fills the height and not just the width.
      const tall = Math.min(1, Math.max(0, this.size.fh / this.size.fw - 1));
      goal.pitch = 0.38 + (0.6 + 0.25 * tall) * Math.min(1, Math.max(0, (R - 10) / 60));
      goal.dist = this.fit(R, goal.pitch);
    }
    if (first) {
      this.base = { target: goal.target.clone(), dist: goal.dist, yaw: goal.yaw, pitch: goal.pitch };
      this.view = { target: goal.target.clone(), dist: goal.dist, yaw: goal.yaw, pitch: goal.pitch };
    }
  }

  /** How far away the camera must be for a disc of this radius, seen from this pitch, to fill the focus box. */
  private fit(radius: number, pitch = Math.PI / 2) {
    const across = (radius * this.focal()) / (0.5 * this.size.fw * 0.9);
    const down = (radius * Math.max(0.35, Math.sin(pitch)) * this.focal()) / (0.5 * this.size.fh * 0.9);
    return Math.max(across, down);
  }

  setHighlight(id: string | null) {
    this.highlight = id;
  }

  /** In the hero the view turns a little and drifts back; full screen it roams: all the way round, nearer and farther. */
  setRoam(on: boolean) {
    this.roam = on;
    if (!on) this.user.zoom = Math.min(1.4, Math.max(0.6, this.user.zoom));
  }

  private limits() {
    return this.roam ? { yaw: Infinity, low: -0.45, high: 0.95, near: 0.25, far: 1.8 } : { yaw: 0.9, low: -0.28, high: 0.55, near: 0.6, far: 1.4 };
  }

  /** Drag: turn the view; in the hero it drifts back to rest a few seconds after the last touch. */
  look(dx: number, dy: number) {
    const u = this.user;
    const l = this.limits();
    u.yaw = Math.max(-l.yaw, Math.min(l.yaw, u.yaw - dx * 0.0045));
    u.pitch = Math.max(l.low, Math.min(l.high, u.pitch + dy * 0.0035));
    u.vyaw = -dx * 0.002;
    u.vpitch = dy * 0.0015;
    u.idle = 0;
  }

  release() {
    this.user.idle = 0;
  }

  zoom(f: number) {
    const l = this.limits();
    this.user.zoom = Math.max(l.near, Math.min(l.far, this.user.zoom * f));
    this.user.idle = 0;
  }

  setScroll(f: number) {
    this.scroll = Math.max(0, Math.min(1, f));
  }

  /** Flies into a system; resolves once the camera is there. */
  fly(id: string): Promise<void> {
    const i = this.plans.findIndex((p) => p.id === id);
    if (i < 0) return Promise.resolve();
    const p = this.plans[i];
    return new Promise((done) => {
      const to: View = {
        target: new Vector3(p.x, p.y, p.z),
        dist: (p.beltR * 0.9 * this.focal()) / (0.5 * Math.min(this.size.fw, this.size.fh)),
        yaw: this.view.yaw + 0.4,
        pitch: 0.62,
      };
      this.flight = { from: { ...this.view, target: this.view.target.clone() }, to, start: this.clock, dur: 1.25, done };
      if (!this.running) this.start();
    });
  }

  /** Each system's place on the canvas, in CSS pixels, called once a frame. */
  onProject(cb: (p: Projection[]) => void) {
    this.onFrame = cb;
  }

  pick(x: number, y: number): string | null {
    let best: string | null = null;
    let score = Infinity;
    this.plans.forEach((p, i) => {
      const pr = this.projections[i];
      if (!pr?.on) return;
      const reach = Math.max(pr.r * 1.15, 18);
      const d = Math.hypot(pr.x - x, pr.y - y) / reach;
      if (d < 1 && d < score) {
        score = d;
        best = p.id;
      }
    });
    return best;
  }

  start() {
    if (this.running || this.disposed) return;
    this.running = true;
    this.last = 0;
    this.rafAt = 0;
    this.skip = 0;
    this.perf = { since: 0, n: 0, slow: 0, crawl: 0 };
    this.raf = requestAnimationFrame(this.tick);
  }

  stop() {
    this.running = false;
    cancelAnimationFrame(this.raf);
  }

  private tick = (now: number) => {
    if (!this.running) return;
    this.raf = requestAnimationFrame(this.tick);
    if (!this.primed) return;
    if (this.rafAt) {
      const d = now - this.rafAt;
      if (d > 2 && d < 40) this.interval += (d - this.interval) * 0.1;
    }
    this.rafAt = now;
    // About 60 frames a second at most, evenly spaced: a 120 or 144 Hz screen draws every other frame, while a 60, 75
    // or 90 Hz one draws every frame rather than drop to half its rate.
    if (++this.skip < Math.max(1, Math.floor(FRAME_MS / this.interval + 0.1))) return;
    this.skip = 0;
    const gap = this.last ? frameStep(now, this.last, Infinity) : FRAME_MS;
    const dt = Math.min(0.05, gap / 1000);
    this.last = now;
    this.clock += dt;
    this.updateSystems(dt);
    this.updateCamera(dt);
    this.draw();
    this.adapt(now, gap);
  };

  private updateSystems(dt: number) {
    this.uniforms.uTime.value = this.clock;
    const k = 1 - Math.exp(-dt * 6);
    this.selIndex = -1;
    this.plans.forEach((p, i) => {
      const s = this.state.get(p.id)!;
      s.time += dt * s.pace;
      const on = this.highlight === p.id;
      if (on) this.selIndex = i;
      s.glow += ((on ? 1 : 0) - s.glow) * k;
      s.flash = Math.max(0, s.flash - dt * 0.7);
      s.birth = Math.min(1, s.birth + dt * 0.7);
      const b = ease(s.birth);
      this.sysPos.set([p.x, p.y, p.z, b], i * 4);
      this.sysA.set([s.time, s.glow, s.flash, p.live ? 1 : 0], i * 4);
    });
    this.selAlpha += ((this.selIndex >= 0 && !this.flight ? 1 : 0) - this.selAlpha) * k;
    const mat = this.selection.material as ShaderMaterial;
    if (this.selIndex >= 0) {
      const p = this.plans[this.selIndex];
      (mat.uniforms.uSel.value as Vector3).set(p.x, p.y, p.z);
      mat.uniforms.uSelSize.value = p.beltR * 2.5 * this.uniforms.uSysScale.value;
    }
    mat.uniforms.uSelAlpha.value = this.selAlpha;
  }

  private updateCamera(dt: number) {
    const k = 1 - Math.exp(-dt * 1.6);
    const g = this.baseGoal;
    const b = this.base;
    b.target.lerp(g.target, k);
    b.dist += (g.dist - b.dist) * k;
    b.yaw = lerpAngle(b.yaw, g.yaw, k);
    b.pitch += (g.pitch - b.pitch) * k;

    const u = this.user;
    u.idle += dt;
    if (u.idle > 0.05) {
      const l = this.limits();
      u.yaw = Math.max(-l.yaw, Math.min(l.yaw, u.yaw + u.vyaw));
      u.pitch = Math.max(l.low, Math.min(l.high, u.pitch + u.vpitch));
      u.vyaw *= Math.exp(-dt * 7);
      u.vpitch *= Math.exp(-dt * 7);
    }
    if (u.idle > 7 && !this.roam) {
      const back = 1 - Math.exp(-dt * 0.5);
      u.yaw -= u.yaw * back;
      u.pitch -= u.pitch * back;
      u.zoom += (1 - u.zoom) * back;
    }
    const t = this.clock;
    const rest: View = {
      target: b.target,
      dist: b.dist * u.zoom * (1 + this.scroll * 0.1),
      yaw: b.yaw + u.yaw + 0.11 * Math.sin(t * 0.043) + 0.03 * Math.sin(t * 0.13),
      pitch: Math.max(0.08, Math.min(1.35, b.pitch + u.pitch + 0.035 * Math.sin(t * 0.061) + this.scroll * 0.16)),
    };
    const f = this.flight;
    if (f) {
      const k = Math.min(1, (t - f.start) / f.dur);
      const e = ease(k);
      // The camera turns to the system first and closes in after, so it stays in the middle of the frame.
      this.view.target.copy(f.from.target).lerp(f.to.target, ease(Math.min(1, k * 1.8)));
      this.view.dist = Math.exp(Math.log(f.from.dist) + (Math.log(f.to.dist) - Math.log(f.from.dist)) * e);
      this.view.yaw = lerpAngle(f.from.yaw, f.to.yaw, e);
      this.view.pitch = f.from.pitch + (f.to.pitch - f.from.pitch) * e;
      if (t - f.start >= f.dur) {
        this.flight = undefined;
        f.done();
      }
    } else {
      this.view.target.copy(rest.target);
      this.view.dist = rest.dist;
      this.view.yaw = rest.yaw;
      this.view.pitch = rest.pitch;
    }
    const v = this.view;
    const cp = Math.cos(v.pitch);
    this.camera.position.set(v.target.x + v.dist * cp * Math.sin(v.yaw), v.target.y + v.dist * Math.sin(v.pitch), v.target.z + v.dist * cp * Math.cos(v.yaw));
    this.camera.lookAt(v.target);
    this.camera.updateMatrixWorld();

    this.project();
  }

  /**
   * Each system's place on the canvas. Far away a system is drawn larger than life, as a map draws a town, but never so
   * large that on screen it meets a neighbour.
   */
  private project() {
    const f = this.focal();
    const cam = this.camera.position;
    const sinP = Math.max(0.25, Math.sin(this.view.pitch));
    const base = this.base0;
    this.plans.forEach((p, i) => {
      const pr = this.projections[i];
      const v = this.tmp.set(p.x, p.y, p.z);
      const depth = v.distanceTo(cam);
      v.project(this.camera);
      pr.on = v.z < 1 && Math.abs(v.x) < 1.2 && Math.abs(v.y) < 1.2;
      pr.x = ((v.x + 1) / 2) * this.size.w;
      pr.y = ((1 - v.y) / 2) * this.size.h;
      base[i] = (p.beltR * f) / Math.max(0.1, depth);
    });
    let scale = 1;
    if (this.plans.length) {
      const mean = base.slice(0, this.plans.length).reduce((a, b) => a + b, 0) / this.plans.length;
      let room = 3;
      for (let i = 0; i < this.plans.length; i++)
        for (let j = i + 1; j < this.plans.length; j++) {
          const a = this.projections[i];
          const b = this.projections[j];
          room = Math.min(room, Math.hypot(a.x - b.x, (a.y - b.y) / sinP) / ((base[i] + base[j]) * 1.1));
        }
      // Larger than life when there is room; when there isn't, as with a crowded galaxy, smaller, so none ever touch.
      scale = Math.max(0.3, Math.min(room, Math.max(1, Math.min((this.lite ? 22 : 26) / mean, 3))));
    }
    this.uniforms.uSysScale.value = scale;
    this.uniforms.uDetail.value = Math.min(1, 1 / scale);
    this.projections.forEach((pr, i) => {
      pr.r = base[i] * scale;
      pr.ry = pr.r * sinP;
    });
    this.onFrame?.(this.projections);
  }

  private draw() {
    if (this.composer) this.composer.render();
    else this.renderer.render(this.scene, this.camera);
  }

  /**
   * Every two seconds: when most frames ran late, later than a browser's own 30 a second cap (as Chrome's energy saver
   * sets on battery, which no drop in quality would lift), it gives up sharpness, then the bloom; and when even the
   * plainest picture crawls below 20 a second, it hands the hero back to the flat orbit.
   */
  private adapt(now: number, gap: number) {
    const w = this.perf;
    w.since ||= now;
    w.n++;
    if (gap > 36) w.slow++;
    if (gap > 50) w.crawl++;
    if (now - w.since < 2000) return;
    this.perf = { since: now, n: 0, slow: 0, crawl: 0 };
    if (w.slow * 2 <= w.n) return;
    if (this.dpr > 1) {
      this.dpr = Math.max(1, this.dpr - 0.25);
      this.renderer.setPixelRatio(this.dpr);
      this.composer?.setPixelRatio(this.dpr);
      this.uniforms.uDpr.value = this.dpr;
      this.setLayout(this.size.w, this.size.h, { x: this.size.fx, y: this.size.fy, w: this.size.fw, h: this.size.fh });
    } else if (this.composer) this.disableBloom();
    else if (w.crawl * 2 > w.n) {
      this.stop();
      this.onFail();
    }
  }

  dispose() {
    this.disposed = true;
    this.stop();
    this.renderer.domElement.removeEventListener("webglcontextlost", this.lost);
    for (const o of [...this.layers, ...this.systemLayers, this.selection]) {
      const m = o as Points;
      m.geometry.dispose();
      (m.material as ShaderMaterial).dispose();
    }
    this.composer?.dispose();
    this.renderer.dispose();
    if (!this.renderer.getContext().isContextLost()) this.renderer.forceContextLoss();
  }
}

function incline(p: Vector3, incl: number, node: number) {
  const ci = Math.cos(incl);
  const si = Math.sin(incl);
  const y = -p.z * si;
  const z = p.z * ci;
  const cn = Math.cos(node);
  const sn = Math.sin(node);
  return p.set(cn * p.x - sn * z, y, sn * p.x + cn * z);
}
