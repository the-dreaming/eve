import { test } from 'node:test';
import assert from 'node:assert/strict';
import { mkdtemp, mkdir, writeFile, rm } from 'node:fs/promises';
import { createServer } from 'node:http';
import os from 'node:os';
import path from 'node:path';
import { spawnSync } from 'node:child_process';
import { createEve } from './eve.js';

test('discovers platform token without EVE_HOME and ignores similarly named project files', async () => {
  const temp = await mkdtemp(path.join(os.tmpdir(), 'eve-discovery-'));
  const oldHome = process.env.HOME, oldEve = process.env.EVE_HOME, oldXdg = process.env.XDG_DATA_HOME;
  const dir = process.platform === 'darwin' ? path.join(temp, 'Library', 'Application Support', 'Eve') : path.join(temp, 'data', 'eve');
  if (process.platform === 'win32') return;
  await mkdir(dir, { recursive: true });
  await writeFile(path.join(dir, 'token'), 'platform-token\n');
  process.env.HOME = temp; process.env.XDG_DATA_HOME = path.join(temp, 'data'); delete process.env.EVE_HOME;
  const received = [];
  const server = createServer((req, res) => { received.push(req.headers.authorization); req.resume(); res.end('{}'); });
  await new Promise(resolve => server.listen(0, '127.0.0.1', resolve));
  try {
    const handlers = {};
    createEve({ on: (name, fn) => handlers[name] = fn }, server.address().port);
    const ctx = { cwd: temp, sessionManager: { getSessionId: () => 'id', getSessionFile: () => 'file' } };
    await handlers.session_start({}, ctx);
    assert.deepEqual(received, ['Bearer platform-token', 'Bearer platform-token']);
  } finally {
    await new Promise(resolve => server.close(resolve));
    for (const [key, value] of [['HOME', oldHome], ['EVE_HOME', oldEve], ['XDG_DATA_HOME', oldXdg]]) {
      if (value === undefined) delete process.env[key]; else process.env[key] = value;
    }
    await rm(temp, { recursive: true, force: true });
  }
});

test('real Pi loader accepts the artifact in ephemeral RPC mode when available', async t => {
  const temp = await mkdtemp(path.join(os.tmpdir(), 'eve-pi-loader-'));
  try {
    const result = spawnSync('pi', ['--no-extensions', '--no-session', '-e', path.resolve('internal/integrations/pi/eve.js'), '--mode', 'rpc', '--agent-dir', path.join(temp, 'agent')], {
      input: '{"id":"smoke","type":"get_state"}\n', encoding: 'utf8', timeout: 15000, env: { ...process.env, EVE_HOME: temp },
    });
    if (result.error?.code === 'ENOENT') return t.skip('pi not installed');
    assert.equal(result.status, 0, result.stderr);
    assert.match(result.stdout, /"id":"smoke"/);
    assert.doesNotMatch(result.stderr, /extension.*(error|failed)/i);
  } finally { await rm(temp, { recursive: true, force: true }); }
});
