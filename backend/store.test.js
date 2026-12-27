import { test, before } from 'node:test';
import assert from 'node:assert/strict';
import { execFile } from 'node:child_process';
import { promisify } from 'node:util';
import { mkdtemp, mkdir, writeFile } from 'node:fs/promises';
import net from 'node:net';
import { tmpdir } from 'node:os';
import path from 'node:path';
import { Store, ConflictError, InvalidTreeError, splitArgs } from './store.js';

const exec = promisify(execFile);
let remote;
let root;

// A bare repo shaped like romaine-life/at: two commands, a menu running both, a bookmarks tree.
before(async () => {
  root = await mkdtemp(path.join(tmpdir(), 'fzt-store-'));
  const seed = path.join(root, 'seed');
  remote = path.join(root, 'remote.git');
  await mkdir(path.join(seed, 'commands'), { recursive: true });
  await mkdir(path.join(seed, 'trees'), { recursive: true });
  await writeFile(path.join(seed, 'commands', 'lightson.ps1'), 'lights on\n');
  await writeFile(path.join(seed, 'commands', 'launch.ps1'), 'launch\n');
  const menu = [
    { name: 'lights', children: [{ name: 'lightson' }] },
    { name: 'chrome', action: "launch 'Google Chrome' 'Chrome'" },
    { name: 'docs', url: 'https://example.com' },
  ];
  await writeFile(path.join(seed, 'trees', 'u-menu.json'), JSON.stringify({ version: 12, updatedAt: 'x', tree: menu }));
  await writeFile(path.join(seed, 'trees', 'u-bookmarks.json'), JSON.stringify({ version: 3, updatedAt: 'x', tree: [] }));
  const git = (...a) => exec('git', ['-C', seed, ...a]);
  await exec('git', ['init', '-q', '-b', 'main', seed]);
  await git('add', '.');
  await git('-c', 'user.name=t', '-c', 'user.email=t@t', 'commit', '-q', '-m', 'seed');
  await exec('git', ['clone', '-q', '--bare', seed, remote]);
});

const actor = { name: 'Machine: fixture', email: 'fixture@service.machine.romaine.life', sub: 'device:owner/fixture' };
const open = name => Store.open({ repoUrl: remote, dir: path.join(root, name) });

test('a deploy key is never offered without a pinned host key', async () => {
  await assert.rejects(Store.open({ repoUrl: remote, dir: path.join(root, 'unpinned'), deployKey: 'private' }), /pinned SSH host key/);
});

test('reads a tree, and a missing one as null', async () => {
  const store = await open('read');
  assert.equal((await store.read('u-menu')).version, 12);
  assert.equal(await store.read('nobody-bookmarks'), null);
});

test('a write with the current version commits the next one to main', async () => {
  const store = await open('write');
  const saved = await store.write('u-bookmarks', [{ name: 'a', url: 'https://a' }], 3, actor);
  assert.equal(saved.version, 4);
  const history = await exec('git', ['-C', store.dir, 'log', '-1', '--format=%an <%ae>']);
  assert.equal(history.stdout.trim(), 'Machine: fixture <fixture@service.machine.romaine.life>');
  const other = await open('write-check');
  assert.equal((await other.read('u-bookmarks')).version, 4);
});

test('a stale baseVersion is a conflict carrying the current tree', async () => {
  const store = await open('stale');
  await assert.rejects(store.write('u-bookmarks', [], 1, actor), err => {
    assert.ok(err instanceof ConflictError);
    assert.ok(err.current.version >= 4);
    return true;
  });
});

test('a save without a version never replaces a saved list', async () => {
  const store = await open('no-version');
  const before = await store.read('u-bookmarks');
  for (const none of [undefined, null]) {
    await assert.rejects(store.write('u-bookmarks', [{ name: 'old' }], none, actor), err => {
      assert.ok(err instanceof ConflictError);
      assert.deepEqual(err.current, before);
      return true;
    });
  }
  assert.deepEqual(await store.read('u-bookmarks'), before);
  assert.equal((await store.write('new-bookmarks', [{ name: 'first' }], null, actor)).version, 1);
});

test('a menu may run built-ins and programs, which have no script in the store', async () => {
  const store = await open('builtins');
  const current = await store.read('u-menu');
  const tree = [...current.tree,
    { name: 'lightsoff', action: 'lights off 30', quick: true },
    { name: 'windows', action: 'folder:windows' },
    { name: 'tuner', action: "uv run 'D:\\repos\\guitar-looper-cli\\guitar-tuner\\tuner.py'" },
    { name: 'fnlock' }];
  assert.equal((await store.write('u-menu', tree, current.version, actor)).version, current.version + 1);
});

test('an action whose quote is never closed is refused', async () => {
  const store = await open('unclosed');
  const current = await store.read('u-menu');
  const tree = [...current.tree, { name: 'broken', action: "launch 'Google Chrome" }];
  await assert.rejects(store.write('u-menu', tree, current.version, actor), err => {
    assert.ok(err instanceof InvalidTreeError);
    assert.match(err.message, /\/broken: a quote in its action is never closed/);
    return true;
  });
});

test('an action naming a home-sync install path is refused, pointing at tool:', async () => {
  for (const action of [
    "'${ProgramFiles}\\at-home\\recorder\\current\\recorder.exe'",
    '"C:\\Program Files\\at-home\\gvoice-tui\\current\\gvoice-tui.exe" --x',
    'C:/Program Files/at-home/fzt-picker/v0.1.9/fzt-files.exe',
    '%ProgramFiles%\\at-home\\spt\\current\\spotify_player.exe',
  ]) {
    const store = await open('install-path');
    const current = await store.read('u-menu');
    const tree = [...current.tree, { name: 'pinned', action }];
    await assert.rejects(store.write('u-menu', tree, current.version, actor), err => {
      assert.ok(err instanceof InvalidTreeError, action);
      assert.match(err.message, /\/pinned: .*home-sync install path.*tool:<name>/, action);
      return true;
    });
  }
});

test('tool: actions and other paths are allowed', async () => {
  const store = await open('tool-actions');
  const current = await store.read('u-menu');
  const tree = [...current.tree,
    { name: 'recorder', action: 'tool:recorder' },
    { name: 'files', action: 'tool:fzt-picker/fzt-files.exe' },
    { name: 'spt', action: 'system:spotify tool:spt -c tool-config:spt' },
    { name: 'other', action: '"C:\\Program Files\\Other\\app.exe"' }];
  assert.equal((await store.write('u-menu', tree, current.version, actor)).version, current.version + 1);
});

test('splitArgs reads an action as fzt-automate does', () => {
  assert.deepEqual(splitArgs("launch 'Slay the Spire 2' steam://rungameid/2868840"), ['launch', 'Slay the Spire 2', 'steam://rungameid/2868840']);
  assert.deepEqual(splitArgs("launch 'Assassin''s Creed' x"), ['launch', "Assassin's Creed", 'x']);
  assert.deepEqual(splitArgs('"C:\\Program Files\\x.exe" -c ""'), ['C:\\Program Files\\x.exe', '-c', '']);
  assert.equal(splitArgs("a 'b"), null);
});

test('a menu may not drop the last entry for a command', async () => {
  const store = await open('drop');
  const current = await store.read('u-menu');
  const tree = current.tree.filter(n => n.name !== 'lights');
  await assert.rejects(store.write('u-menu', tree, current.version, actor), err => {
    assert.ok(err instanceof InvalidTreeError);
    assert.match(err.message, /'lightson' would have no menu entry/);
    return true;
  });
});

test('moving entries between folders is allowed', async () => {
  const store = await open('move');
  const current = await store.read('u-menu');
  const tree = [{ name: 'misc', children: [{ name: 'lightson' }, current.tree[1]] }, current.tree[2]];
  assert.equal((await store.write('u-menu', tree, current.version, actor)).version, current.version + 1);
});

test('a writer that lost the push race retries from the new main', async () => {
  const a = await open('race-a');
  const b = await open('race-b');
  const { version } = await b.read('u-bookmarks');
  await b.write('u-bookmarks', [{ name: 'b' }], version, 'b');
  // a still holds the older clone; its write lands after b's.
  const saved = await a.write('u-bookmarks', [{ name: 'a' }], version + 1, 'a');
  const check = await open('race-check');
  assert.deepEqual((await check.read('u-bookmarks')).tree, [{ name: 'a' }]);
  assert.equal((await check.read('u-bookmarks')).version, saved.version);
});

test('tree ids cannot leave the trees folder', async () => {
  const store = await open('ids');
  await assert.rejects(store.read('../commands/x'), InvalidTreeError);
});

test('a save whose push is refused is not read back as if it were saved', async () => {
  const store = await open('refused');
  const before = await store.read('u-bookmarks');
  await exec('git', ['-C', store.dir, 'remote', 'set-url', '--push', 'origin', path.join(root, 'nowhere.git')]);
  await assert.rejects(store.write('u-bookmarks', [{ name: 'lost' }], before.version, actor));
  assert.deepEqual(await store.read('u-bookmarks'), before);
});

test('a server that never answers does not hold up the store for good', async () => {
  const store = await open('silent');
  const held = new Set();
  const silent = net.createServer(s => held.add(s)).listen(0, '127.0.0.1');
  await new Promise(resolve => silent.once('listening', resolve));
  // The server goes away after three seconds, so without the limit this fails and still ends.
  let waited = false;
  const away = () => {
    for (const s of held) s.destroy();
    silent.close();
  };
  const timer = setTimeout(() => { waited = true; away(); }, 3000);
  try {
    const url = `http://127.0.0.1:${silent.address().port}/at.git`;
    await assert.rejects(Store.open({ repoUrl: url, dir: path.join(root, 'silent-clone'), gitMs: 500 }));
    await exec('git', ['-C', store.dir, 'remote', 'set-url', 'origin', url]);
    store.fetchedAt = 0;
    store.gitMs = 500;
    await assert.rejects(store.read('u-bookmarks'));
    await exec('git', ['-C', store.dir, 'remote', 'set-url', 'origin', remote]);
    store.gitMs = 60_000;
    assert.ok((await store.read('u-bookmarks')).version);
    assert.equal(waited, false);
  } finally {
    clearTimeout(timer);
    away();
  }
});
