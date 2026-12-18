import { test } from 'node:test';
import assert from 'node:assert/strict';
import { createServer } from 'node:http';
import { mkdtemp, writeFile, rm, symlink } from 'node:fs/promises';
import { spawnSync } from 'node:child_process';
import os from 'node:os';
import path from 'node:path';
import { createEve } from './eve.js';

const timestamp = '2025-01-01T00:00:00.000Z';
const msg = (id, role, content) => ({ type: 'message', id, timestamp, message: { role, content, timestamp: Date.parse(timestamp) } });

async function fixture(run) {
  const home = await mkdtemp(path.join(os.tmpdir(), 'eve-pi-'));
  const old = process.env.EVE_HOME;
  process.env.EVE_HOME = home;
  await writeFile(path.join(home, 'token'), 'test-secret\n');
  const calls = [];
  let behavior = () => ({ context: '' });
  const server = createServer(async (req, res) => {
    const chunks = [];
    for await (const chunk of req) chunks.push(chunk);
    calls.push({ path: req.url, auth: req.headers.authorization, body: JSON.parse(Buffer.concat(chunks)) });
    const result = await behavior(req.url, calls.at(-1).body);
    if (result === null) return;
    res.writeHead(result.status || 200, { 'content-type': 'application/json' });
    res.end(JSON.stringify(result));
  });
  await new Promise((resolve, reject) => server.once('error', reject).listen(0, '127.0.0.1', resolve));
  const handlers = {};
  createEve({ on(name, handler) { handlers[name] = handler; } }, server.address().port);
  let branch = [];
  let sessionFile = '/tmp/session.jsonl';
  const ctx = { cwd: '/work/project', sessionManager: {
    getSessionId: () => 's1', getSessionFile: () => sessionFile,
    getHeader: () => ({ timestamp }), getBranch: () => branch,
  } };
  try { await run({ calls, handlers, ctx, setBranch: b => branch = b, ephemeral: () => sessionFile = undefined, respond: b => behavior = b, home }); }
  finally {
    server.closeAllConnections();
    await new Promise(resolve => server.close(resolve));
    if (old === undefined) delete process.env.EVE_HOME; else process.env.EVE_HOME = old;
    await rm(home, { recursive: true, force: true });
  }
}

test('bootstrap and recall use authenticated local API and persist only custom context', async () => fixture(async ({ calls, handlers, ctx, respond }) => {
  respond(route => ({ context: route === '/bootstrap' ? 'base' : route === '/recall' ? 'memory' : '' }));
  await handlers.session_start({}, ctx);
  const result = await handlers.before_agent_start({ messageType: 'user', prompt: 'a prompt' }, ctx);
  assert.deepEqual(result, { message: { customType: 'eve.context', content: 'base\n\nmemory', display: false } });
  assert.deepEqual(calls.map(c => c.path), ['/context/reset', '/bootstrap', '/recall']);
  assert.ok(calls.every(c => c.auth === 'Bearer test-secret' && c.body.session_id === 's1' && c.body.source === 'pi'));
  assert.equal(calls[2].body.prompt, 'a prompt');
  assert.equal(await handlers.before_agent_start({ messageType: 'custom' }, ctx), undefined);
}));

test('captures current branch only, full text and timestamps, deterministic across reload', async () => fixture(async ({ calls, handlers, ctx, setBranch }) => {
  const long = 'é'.repeat(30000);
  setBranch([msg('1', 'user', 'hello'), msg('2', 'assistant', [{ type: 'thinking', thinking: 'secret thought' }, { type: 'text', text: long }, { type: 'toolCall', arguments: { secret: 1 } }]), msg('3', 'toolResult', 'secret output'), { type: 'custom_message', content: 'Eve output' }, { type: 'branch_summary', summary: 'old branch' }]);
  await handlers.session_shutdown({}, ctx);
  const first = calls.at(-1).body;
  assert.equal(first.id, 's1'); assert.equal(first.origin, 'pi'); assert.equal(first.project, 'project');
  assert.deepEqual(first.messages, [{ role: 'user', text: 'hello', timestamp }, { role: 'assistant', text: long, timestamp }]);
  assert.equal(first.source_time, timestamp);
  await handlers.session_shutdown({}, ctx);
  assert.equal(calls.at(-1).body.content_hash, first.content_hash);
  setBranch([msg('1', 'user', 'hello'), msg('4', 'assistant', 'new branch')]);
  await handlers.session_tree({}, ctx);
  assert.deepEqual(calls.slice(-2).map(c => c.path), ['/context/reset', '/digest/snapshot']);
  assert.deepEqual(calls.at(-1).body.messages.map(m => m.text), ['hello', 'new branch']);
  assert.notEqual(calls.at(-1).body.content_hash, first.content_hash);
  await handlers.session_compact({}, ctx);
  assert.equal(calls.at(-1).path, '/context/reset');
}));

test('ephemeral session is entirely ignored; oversized snapshots are not truncated', async () => fixture(async ({ calls, handlers, ctx, setBranch, ephemeral }) => {
  setBranch([msg('1', 'user', 'x'.repeat(8 * 1024 * 1024))]);
  await handlers.session_shutdown({}, ctx);
  assert.equal(calls.length, 0);
  ephemeral();
  await handlers.session_start({}, ctx);
  await handlers.before_agent_start({ messageType: 'user', prompt: 'test' }, ctx);
  await handlers.session_tree({}, ctx);
  await handlers.session_shutdown({}, ctx);
  assert.equal(calls.length, 0);
}));

test('snapshot normalized size includes identity, hash and per-message overhead exactly', async () => fixture(async ({ calls, handlers, ctx, setBranch }) => {
  const overhead = 2 * Buffer.byteLength('s1') + Buffer.byteLength('project') + Buffer.byteLength('pi') + 64 + Buffer.byteLength('user') + 64;
  setBranch([msg('1', 'user', 'x'.repeat(8 * 1024 * 1024 - overhead))]);
  await handlers.session_shutdown({}, ctx);
  assert.equal(calls.length, 1);
  setBranch([msg('1', 'user', 'x'.repeat(8 * 1024 * 1024 - overhead + 1))]);
  await handlers.session_shutdown({}, ctx);
  assert.equal(calls.length, 1);
}));

test('missing credentials and errors fail open, without exposing token or following redirects', async () => fixture(async ({ calls, handlers, ctx, respond, home }) => {
  await rm(path.join(home, 'token'));
  await handlers.session_start({}, ctx);
  assert.equal(calls.length, 0);
  await writeFile(path.join(home, 'token'), 'other-secret');
  respond(() => ({ status: 302 }));
  await handlers.session_start({}, ctx);
  assert.equal(await handlers.before_agent_start({ messageType: 'user', prompt: 'prompt' }, ctx), undefined);
  await handlers.session_shutdown({}, ctx);
  assert.ok(calls.every(c => c.auth === 'Bearer other-secret'));
}));

test('refuses symlink, oversized token, and FIFO without blocking', async () => fixture(async ({ calls, handlers, ctx, home }) => {
  const token = path.join(home, 'token');
  await rm(token);
  await writeFile(path.join(home, 'real'), 'secret');
  await symlink(path.join(home, 'real'), token);
  await handlers.session_start({}, ctx);
  await rm(token);
  await writeFile(token, 'x'.repeat(4097));
  await handlers.session_start({}, ctx);
  await rm(token);
  if (process.platform !== 'win32') {
    assert.equal(spawnSync('mkfifo', [token]).status, 0);
    const start = Date.now();
    await handlers.session_start({}, ctx);
    assert.ok(Date.now() - start < 1000);
  }
  assert.equal(calls.length, 0);
}));

test('new session clears old bootstrap even when bootstrap fails or session is ephemeral', async () => fixture(async ({ handlers, ctx, respond, ephemeral }) => {
  respond(route => ({ context: route === '/bootstrap' ? 'old context' : '' }));
  await handlers.session_start({}, ctx);
  ctx.sessionManager.getSessionId = () => 's2';
  respond(route => ({ status: route === '/bootstrap' ? 503 : 200, context: '' }));
  await handlers.session_start({}, ctx);
  assert.equal(await handlers.before_agent_start({ messageType: 'user', prompt: 'new' }, ctx), undefined);
  respond(route => ({ context: route === '/bootstrap' ? 'old context' : '' }));
  await handlers.session_start({}, ctx);
  ephemeral();
  await handlers.session_start({}, ctx);
  ctx.sessionManager.getSessionFile = () => '/tmp/new.jsonl';
  assert.equal(await handlers.before_agent_start({ messageType: 'user', prompt: 'new' }, ctx), undefined);
}));

test('an in-flight old bootstrap cannot restore state after a new session starts', async () => fixture(async ({ handlers, ctx, respond, ephemeral }) => {
  let release, started;
  const waiting = new Promise(resolve => started = resolve);
  const blocked = new Promise(resolve => release = resolve);
  respond(async route => {
    if (route === '/bootstrap') { started(); await blocked; return { context: 'old context' }; }
    return {};
  });
  const oldStart = handlers.session_start({}, ctx);
  await waiting;
  ephemeral();
  await handlers.session_start({}, ctx);
  release();
  await oldStart;
  ctx.sessionManager.getSessionFile = () => '/tmp/new.jsonl';
  ctx.sessionManager.getSessionId = () => 's2';
  assert.equal(await handlers.before_agent_start({ messageType: 'user', prompt: 'new' }, ctx), undefined);
}));

for (const replacement of ['new', 'ephemeral']) {
  test(`blocked old reset cannot bootstrap or affect ${replacement} session`, async () => fixture(async ({ calls, handlers, ctx, respond, ephemeral }) => {
    let release, started;
    const waiting = new Promise(resolve => started = resolve);
    const blocked = new Promise(resolve => release = resolve);
    let first = true;
    respond(async route => {
      if (route === '/context/reset' && first) { first = false; started(); await blocked; }
      return { context: route === '/bootstrap' ? 'new context' : '' };
    });
    const oldStart = handlers.session_start({}, ctx);
    await waiting;
    ctx.sessionManager.getSessionId = () => 's2';
    ctx.cwd = '/work/new';
    if (replacement === 'ephemeral') ephemeral();
    const newStart = handlers.session_start({}, ctx);
    release();
    await Promise.all([oldStart, newStart]);
    assert.deepEqual(calls.map(c => [c.path, c.body.session_id, c.body.cwd]), replacement === 'new' ? [
      ['/context/reset', 's1', '/work/project'], ['/context/reset', 's2', '/work/new'], ['/bootstrap', 's2', '/work/new'],
    ] : [['/context/reset', 's1', '/work/project']]);
    if (replacement === 'new') {
      const result = await handlers.before_agent_start({ messageType: 'user', prompt: 'new' }, ctx);
      assert.equal(result?.message.content, 'new context');
    }
  }));
}

test('stale failed bootstrap does not reset after an ephemeral transition', async () => fixture(async ({ calls, handlers, ctx, respond, ephemeral }) => {
  let release, started;
  const waiting = new Promise(resolve => started = resolve);
  const blocked = new Promise(resolve => release = resolve);
  respond(async route => {
    if (route === '/bootstrap') { started(); await blocked; return { status: 503 }; }
    return {};
  });
  const oldStart = handlers.session_start({}, ctx);
  await waiting;
  ephemeral();
  await handlers.session_start({}, ctx);
  release();
  await oldStart;
  assert.deepEqual(calls.map(c => c.path), ['/context/reset', '/bootstrap']);
}));

test('failed bootstrap and recall attempt a best-effort reset', async () => fixture(async ({ calls, handlers, ctx, respond }) => {
  respond(route => ({ status: route === '/bootstrap' || route === '/recall' ? 503 : 200 }));
  await handlers.session_start({}, ctx);
  await handlers.before_agent_start({ messageType: 'user', prompt: 'prompt' }, ctx);
  assert.deepEqual(calls.map(c => c.path), ['/context/reset', '/bootstrap', '/context/reset', '/recall', '/context/reset']);
}));

test('requests are serialized and tree captures the new branch', async () => fixture(async ({ calls, handlers, ctx, setBranch, respond }) => {
  let concurrent = 0, maximum = 0;
  respond(async () => { maximum = Math.max(maximum, ++concurrent); await new Promise(r => setTimeout(r, 25)); concurrent--; return {}; });
  setBranch([msg('1', 'user', 'one')]);
  await Promise.all([handlers.session_tree({}, ctx), handlers.session_shutdown({}, ctx)]);
  assert.equal(maximum, 1);
  assert.deepEqual(calls.map(c => c.path), ['/context/reset', '/digest/snapshot', '/digest/snapshot']);
}));

test('unresponsive Eve times out and does not block Pi indefinitely', async () => fixture(async ({ handlers, ctx, respond }) => {
  respond(() => null);
  const start = Date.now();
  assert.equal(await handlers.before_agent_start({ messageType: 'user', prompt: 'prompt' }, ctx), undefined);
  assert.ok(Date.now() - start < 5000);
}));
