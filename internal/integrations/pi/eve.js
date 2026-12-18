import { createHash } from 'node:crypto';
import { constants } from 'node:fs';
import { open } from 'node:fs/promises';
import http from 'node:http';
import os from 'node:os';
import path from 'node:path';

const ORIGIN = 'pi';
const MAX_SNAPSHOT = 8 * 1024 * 1024;
const MAX_WIRE = 16 * 1024 * 1024;
const MAX_RESPONSE = 1024 * 1024;
const CONTEXT_TIMEOUT = 3500;
const DIGEST_TIMEOUT = 10000;

function dataDirectory() {
  if (process.env.EVE_HOME) return process.env.EVE_HOME;
  if (process.platform === 'win32') return process.env.LOCALAPPDATA ? path.join(process.env.LOCALAPPDATA, 'Eve') : '';
  if (process.platform === 'darwin') return path.join(os.homedir(), 'Library', 'Application Support', 'Eve');
  return path.join(process.env.XDG_DATA_HOME || path.join(os.homedir(), '.local', 'share'), 'eve');
}

async function readToken(directory) {
  let file;
  try {
    file = await open(path.join(directory, 'token'), constants.O_RDONLY | constants.O_NOFOLLOW | constants.O_NONBLOCK);
    const stat = await file.stat();
    if (!stat.isFile() || stat.size > 4096) return;
    const buffer = Buffer.alloc(4097);
    const { bytesRead } = await file.read(buffer, 0, buffer.length, 0);
    if (bytesRead > 4096) return;
    const token = buffer.subarray(0, bytesRead).toString('utf8').trim();
    if (token && !/[\r\n]/.test(token)) return token;
  } finally {
    await file?.close();
  }
}

async function post(route, payload, timeout, port) {
  const directory = dataDirectory();
  if (!directory) return;
  let timer;
  const token = await Promise.race([
    readToken(directory),
    new Promise(resolve => { timer = setTimeout(resolve, timeout); }),
  ]).finally(() => clearTimeout(timer));
  if (!token) return;
  const body = JSON.stringify(payload);
  if (Buffer.byteLength(body) > MAX_WIRE) return;
  return await new Promise((resolve, reject) => {
    const request = http.request({
      hostname: '127.0.0.1', port, path: route, method: 'POST',
      headers: { authorization: `Bearer ${token}`, 'content-type': 'application/json', 'content-length': Buffer.byteLength(body) }
    }, response => {
      let size = 0;
      const chunks = [];
      response.on('data', chunk => {
        size += chunk.length;
        if (size > MAX_RESPONSE) response.destroy(new Error('response too large'));
        else chunks.push(chunk);
      });
      response.on('error', reject);
      response.on('end', () => {
        if (response.statusCode < 200 || response.statusCode >= 300) return reject(new Error('Eve request failed'));
        try { resolve(JSON.parse(Buffer.concat(chunks).toString('utf8'))); } catch { reject(new Error('invalid Eve response')); }
      });
    });
    const timer = setTimeout(() => request.destroy(new Error('Eve timeout')), timeout);
    request.on('close', () => clearTimeout(timer));
    request.on('error', reject);
    request.end(body);
  });
}

function textOf(content) {
  if (typeof content === 'string') return content;
  if (!Array.isArray(content)) return '';
  return content.filter(block => block?.type === 'text' && typeof block.text === 'string').map(block => block.text).join('\n');
}

function iso(value) {
  const date = new Date(value);
  return Number.isFinite(date.getTime()) ? date.toISOString() : undefined;
}

function snapshot(ctx) {
  const manager = ctx.sessionManager;
  const session = manager.getSessionId();
  if (!session || !manager.getSessionFile()) return;
  const project = path.basename(path.resolve(ctx.cwd || '.')) || 'unknown';
  const messages = [];
  let sourceTime;
  let size = Buffer.byteLength(session) * 2 + Buffer.byteLength(project) + Buffer.byteLength(ORIGIN) + 64;
  for (const entry of manager.getBranch()) {
    if (entry.type !== 'message' || !['user', 'assistant'].includes(entry.message?.role)) continue;
    const text = textOf(entry.message.content);
    if (!text) continue;
    if (!text.isWellFormed()) return;
    const timestamp = iso(entry.message.timestamp) || iso(entry.timestamp);
    if (timestamp && (!sourceTime || timestamp > sourceTime)) sourceTime = timestamp;
    size += Buffer.byteLength(entry.message.role) + Buffer.byteLength(text) + 64;
    if (size > MAX_SNAPSHOT) return;
    messages.push({ role: entry.message.role, text, ...(timestamp ? { timestamp } : {}) });
  }
  sourceTime ||= iso(manager.getHeader()?.timestamp);
  if (!sourceTime) return;
  const content_hash = createHash('sha256').update(JSON.stringify(messages)).digest('hex');
  return { id: session, session_id: session, origin: ORIGIN, project, content_hash, source_time: sourceTime, messages };
}

export default function eve(pi) {
  return createEve(pi);
}

export function createEve(pi, port = 37841) {
  const send = (route, payload, timeout) => post(route, payload, timeout, port);
  let bootstrap = '';
  let generation = 0;
  let chain = Promise.resolve();
  const serialize = work => {
    const result = chain.then(work).catch(() => undefined);
    chain = result;
    return result;
  };
  const request = (ctx, prompt = '') => ({ source: ORIGIN, session_id: ctx.sessionManager.getSessionId(), cwd: ctx.cwd, prompt });
  const active = ctx => Boolean(ctx.sessionManager.getSessionFile() && ctx.sessionManager.getSessionId());
  const reset = (ctx, timeout = CONTEXT_TIMEOUT) => send('/context/reset', request(ctx), timeout);
  const digest = captured => captured && send('/digest/snapshot', captured, DIGEST_TIMEOUT);
  pi.on('session_start', async (_event, ctx) => {
    bootstrap = '';
    const current = ++generation;
    if (!active(ctx)) return;
    const captured = request(ctx);
    await serialize(async () => {
      if (current !== generation) return;
      await send('/context/reset', captured, CONTEXT_TIMEOUT).catch(() => undefined);
      if (current !== generation) return;
      try {
        const result = await send('/bootstrap', captured, CONTEXT_TIMEOUT);
        if (current === generation) bootstrap = typeof result?.context === 'string' ? result.context : '';
      } catch {
        if (current === generation) await send('/context/reset', captured, 500).catch(() => undefined);
      }
    });
  });
  pi.on('before_agent_start', async (event, ctx) => {
    if (!active(ctx) || event.messageType !== 'user') return;
    const context = await serialize(async () => {
      const initial = bootstrap;
      bootstrap = '';
      let recalled = '';
      try {
        const result = await send('/recall', request(ctx, event.prompt), CONTEXT_TIMEOUT);
        if (typeof result?.context === 'string') recalled = result.context;
      } catch {
        await reset(ctx, 500).catch(() => undefined);
      }
      return [initial, recalled].filter(Boolean).join('\n\n');
    });
    if (context) return { message: { customType: 'eve.context', content: context, display: false } };
  });
  pi.on('session_compact', async (_event, ctx) => {
    if (active(ctx)) await serialize(() => reset(ctx));
  });
  pi.on('session_tree', async (_event, ctx) => {
    if (!active(ctx)) return;
    bootstrap = '';
    let captured;
    try { captured = snapshot(ctx); } catch { }
    await serialize(async () => {
      await reset(ctx).catch(() => undefined);
      await digest(captured);
    });
  });
  pi.on('session_shutdown', async (_event, ctx) => {
    if (!active(ctx)) return;
    let captured;
    try { captured = snapshot(ctx); } catch { return; }
    await serialize(() => digest(captured));
  });
}
