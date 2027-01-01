// Runs the bilingual ZH-EN frontends, mili-yomi-zh, frozen trunk and FiLM voice adapters off the main thread.
// 基于 mili-tts 官方演示 worker（Apache-2.0），增加句间停顿填充与首屏加载等待逻辑。
import { rest, rested } from './reading.js'

const relaxed = WebAssembly.validate(new Uint8Array([0, 97, 115, 109, 1, 0, 0, 0, 1, 5, 1, 96, 0, 1, 123, 3, 2, 1, 0, 10, 15, 1, 13, 0,
  65, 1, 253, 15, 65, 2, 253, 15, 253, 128, 2, 11]));

let mili, module, voices, sampleRate = 24000, hop = 256;
let current = 0, chosen = '';
const adapters = new Map();

const openCache = async () => globalThis.caches?.open("mili-tts").catch(() => null);

async function download(name, received) {
  const cache = await openCache();
  let response = await cache?.match(name);
  if (!response) {
    response = await fetch(name);
    if (!response.ok) throw new Error(`${name}: ${response.status}`);
    cache?.put(name, response.clone()).catch(() => {});
  }
  const chunks = [];
  let length = 0;
  for (const reader = response.body.getReader(); ;) {
    const { done, value } = await reader.read();
    if (done) break;
    chunks.push(value);
    received((length += value.length));
  }
  const bytes = new Uint8Array(length);
  let at = 0;
  for (const chunk of chunks) {
    bytes.set(chunk, at);
    at += chunk.length;
  }
  return bytes;
}

async function forgetOldFiles(names) {
  const cache = await openCache();
  if (!cache) return;
  const wanted = new Set(names.map((name) => new URL(name, location).href));
  for (const request of await cache.keys()) if (!wanted.has(request.url)) await cache.delete(request);
}

function copyIntoWasm(bytes) {
  const at = module.reserve(bytes.length);
  new Uint8Array(module.wasm_memory().buffer, at, bytes.length).set(bytes);
}

async function load() {
  const files = await (await fetch("files.json", { cache: "no-cache" })).json();
  const { glue, wasm } = files[relaxed ? "relaxed" : "simd"];
  voices = files.voices;
  const wanted = [wasm, files.yomi, files.trunk, voices[0].file];
  const total = wanted.reduce((sum, file) => sum + file.size, 0);
  const got = wanted.map(() => 0);
  const [code, yomi, trunk, firstAdapter] = await Promise.all(wanted.map((file, i) => download(file.name, (length) => {
    got[i] = length;
    postMessage({ type: "progress", done: got.reduce((a, b) => a + b, 0) / total });
  })));
  module = await import(`./${glue}`);
  await module.default({ module_or_path: code });
  mili = new module.Mili();
  mili.load_yomi(yomi);
  copyIntoWasm(trunk);
  mili.load_trunk();
  sampleRate = mili.sample_rate();
  hop = mili.hop();
  const firstHandle = addAdapter(firstAdapter, true);
  adapters.set(voices[0].file.name, firstHandle);
  postMessage({ type: "ready", voices: voices.map((v) => v.voice), sampleRate, hop });
  forgetOldFiles([wasm, files.yomi, files.trunk, ...voices.map((v) => v.file)].map((file) => file.name)).catch(() => {});
}

function addAdapter(bytes, warmup = false) {
  copyIntoWasm(bytes);
  const handle = mili.load_adapter();
  if (warmup) mili.speak(["<bos>", "a", "<eos>"], new Uint8Array([0, 1, 0]), handle, 0.98, 0, 0).free();
  return handle;
}

function adapter(file) {
  if (!adapters.has(file.name)) {
    const received = (length) => chosen === file.name && postMessage({ type: "fetch", id: current, done: length / file.size });
    received(0);
    adapters.set(file.name, download(file.name, received).then((bytes) => addAdapter(bytes)).catch((error) => {
      adapters.delete(file.name);
      throw error;
    }));
  }
  return adapters.get(file.name);
}

async function speak({ id, text, voice, speed, pitch }) {
  current = id;
  await ready;
  if (current !== id) return;
  const { file } = voices[voice];
  chosen = file.name;
  const handle = await adapter(file);
  if (current !== id) return;
  const sentences = JSON.parse(mili.read(text));
  postMessage({ type: "read", id, sentences });
  for (const [index, sentence] of sentences.entries()) {
    if (current !== id) return;
    const effectiveSpeed = Math.min(4.0, Math.max(0.25, speed * (sentence.default_speed ?? 1)));
    const start = performance.now();
    const speech = mili.speak(sentence.symbols, Uint8Array.from(sentence.tones), handle, effectiveSpeed, pitch, 0);
    const raw = speech.audio();
    speech.free();
    const pause = rest(text, sentence, sentences[index + 1]) / effectiveSpeed;
    const audio = rested(raw, pause, sampleRate, hop);
    const took = performance.now() - start;
    postMessage({ type: "audio", id, index, audio, took, effectiveSpeed }, [audio.buffer]);
    await new Promise((resolve) => setTimeout(resolve));
    if (current !== id) return;
  }
  postMessage({ type: "done", id });
}

const failed = (id) => (error) => postMessage({ type: "error", id, message: error?.message ?? String(error) });
const ready = load();
ready.catch(failed(0));

onmessage = ({ data }) => {
  if (data.type === "speak") speak(data).catch(failed(data.id));
  if (data.type === "stop") current = 0;
};
