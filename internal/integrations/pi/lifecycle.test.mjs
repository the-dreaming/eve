import { test } from 'node:test';
import assert from 'node:assert/strict';
import { createServer } from 'node:http';
import { mkdtemp, writeFile, rm } from 'node:fs/promises';
import os from 'node:os';
import path from 'node:path';
import { createEve } from './eve.js';

test('fork uses its own identity, failed operations do not reset, and queue errors fail open', async () => {
  const home = await mkdtemp(path.join(os.tmpdir(), 'eve-lifecycle-'));
  const previous = process.env.EVE_HOME;
  process.env.EVE_HOME = home;
  await writeFile(path.join(home, 'token'), 'token');
  const calls = [];
  const server = createServer(async (req, res) => {
    const chunks = []; for await (const part of req) chunks.push(part);
    calls.push({ route: req.url, payload: JSON.parse(Buffer.concat(chunks)) });
    res.writeHead(req.url === '/digest/snapshot' ? 503 : 200);
    res.end('{}');
  });
  await new Promise(resolve => server.listen(0, '127.0.0.1', resolve));
  try {
    const handlers = {};
    createEve({ on: (name, handler) => handlers[name] = handler }, server.address().port);
    let id = 'parent';
    const timestamp = '2025-01-01T00:00:00.000Z';
    const ctx = { cwd: '/work/proj', sessionManager: {
      getSessionId: () => id, getSessionFile: () => 'file', getHeader: () => ({ timestamp }),
      getBranch: () => [{ type: 'message', timestamp, message: { role: 'user', content: 'hello', timestamp: Date.parse(timestamp) } }],
    } };
    assert.equal(handlers.session_compact_failed, undefined);
    assert.equal(handlers.session_before_tree, undefined);
    await handlers.session_shutdown({ reason: 'fork' }, ctx);
    id = 'child';
    await handlers.session_start({ reason: 'fork' }, ctx);
    await handlers.session_shutdown({ reason: 'quit' }, ctx);
    assert.deepEqual(calls.filter(c => c.route === '/digest/snapshot').map(c => c.payload.id), ['parent', 'child']);
    assert.equal(calls.find(c => c.route === '/bootstrap').payload.session_id, 'child');
  } finally {
    server.closeAllConnections(); await new Promise(resolve => server.close(resolve));
    if (previous === undefined) delete process.env.EVE_HOME; else process.env.EVE_HOME = previous;
    await rm(home, { recursive: true, force: true });
  }
});
