// The tree store: a clone of romaine-life/at. A tree is trees/<id>.json, a write is a
// commit pushed straight to main, and git's push is the arbiter between writers
// (another pod mid-rollout, or a merged PR). Every git operation runs one at a time.
import { execFile } from 'node:child_process';
import { promisify } from 'node:util';
import { mkdir, readFile, readdir, rm, writeFile } from 'node:fs/promises';
import path from 'node:path';

const exec = promisify(execFile);

const FRESH_MS = 5000;
const PUSH_ATTEMPTS = 3;
// The longest one git command may take: the next one waits for it, and git sets no limit on connecting.
const GIT_MS = 60_000;
const TREE_ID = /^[A-Za-z0-9][A-Za-z0-9._-]*$/;

export class ConflictError extends Error {
  constructor(current, message = 'Tree has been modified elsewhere.') {
    super(message);
    this.current = current;
  }
}

export class InvalidTreeError extends Error {}

function isUrl(text) {
  return text.includes('://') || /^(https?|mailto):/.test(text);
}

// The action line a menu node runs, or null for folders, URLs and refs. A leaf
// with no action or url runs by its name. Matches tools/check.py in the store,
// which CI runs on PRs.
function actionOf(node) {
  if ('ref' in node) return null;
  if (node.action) {
    if (isUrl(node.action)) return null;
    return node.action.replace(/^folder:/, '');
  }
  if ((node.children && node.children.length) || node.url) return null;
  return node.name || null;
}

// An action line as fzt-automate reads it (FZT-71): an argument list, no shell.
// Words split on spaces; a stretch in single or double quotes is one word, and
// inside it the quote character twice is one of it. Null when a quote is never
// closed.
export function splitArgs(line) {
  const args = [];
  let word = '';
  let inWord = false;
  let quote = null;
  for (let i = 0; i < line.length; i++) {
    const c = line[i];
    if (quote) {
      if (c === quote) {
        if (line[i + 1] === quote) {
          word += c;
          i++;
        } else {
          quote = null;
        }
      } else {
        word += c;
      }
    } else if (c === "'" || c === '"') {
      quote = c;
      inWord = true;
    } else if (c === ' ' || c === '\t') {
      if (inWord) args.push(word);
      word = '';
      inWord = false;
    } else {
      word += c;
      inWord = true;
    }
  }
  if (quote) return null;
  if (inWord) args.push(word);
  return args;
}

// A tool home-sync installs lives under Program Files\at-home\<name>. A menu action
// reaches it as tool:<name>, which fzt-automate resolves from home-sync's list, so an
// action naming the folder itself is refused (HOMECFG-213).
const INSTALL_PATH = /(program ?files|\$\{programfiles\}|%programfiles%)[\\/]+at-home[\\/]/i;

function* menuActions(tree, where = '') {
  if (!Array.isArray(tree)) return;
  for (const node of tree) {
    if (!node || typeof node !== 'object') continue;
    const here = `${where}/${node.name ?? '?'}`;
    const line = actionOf(node);
    if (line) yield [line, here];
    yield* menuActions(node.children, here);
  }
}

export class Store {
  constructor(dir, env, gitMs) {
    this.dir = dir;
    this.env = env;
    this.fetchedAt = 0;
    this.gitMs = gitMs;
    this.queue = Promise.resolve();
  }

  // repoUrl is an SSH URL when deployKey is given, otherwise any URL git can push to.
  static async open({ repoUrl, dir, deployKey, knownHosts, gitMs = GIT_MS }) {
    const env = { ...process.env, GIT_TERMINAL_PROMPT: '0' };
    if (deployKey) {
      if (!knownHosts?.trim()) throw new Error('A pinned SSH host key is required with a deploy key');
      const sshDir = `${dir}.ssh`;
      await mkdir(sshDir, { recursive: true, mode: 0o700 });
      const keyFile = path.join(sshDir, 'deploy_key');
      const hostsFile = path.join(sshDir, 'known_hosts');
      await writeFile(keyFile, deployKey.endsWith('\n') ? deployKey : `${deployKey}\n`, { mode: 0o600 });
      await writeFile(hostsFile, knownHosts);
      // ssh parses this command line like a shell: quote the paths, and give it forward slashes.
      const q = p => `"${p.replace(/\\/g, '/')}"`;
      env.GIT_SSH_COMMAND = `ssh -i ${q(keyFile)} -o IdentitiesOnly=yes -o StrictHostKeyChecking=yes -o UpdateHostKeys=no -o GlobalKnownHostsFile=/dev/null -o UserKnownHostsFile=${q(hostsFile)}`;
    }
    await rm(dir, { recursive: true, force: true });
    await exec('git', ['clone', '-q', repoUrl, dir], { env, timeout: gitMs });
    const store = new Store(dir, env, gitMs);
    await store.git('config', 'user.name', 'fzt-frontend');
    await store.git('config', 'user.email', 'fzt-frontend@romaine.life');
    store.fetchedAt = Date.now();
    return store;
  }

  git(...args) {
    return exec('git', ['-C', this.dir, ...args], { env: this.env, timeout: this.gitMs });
  }

  exclusive(fn) {
    const result = this.queue.then(fn, fn);
    this.queue = result.catch(() => {});
    return result;
  }

  async sync(force = false) {
    if (!force && Date.now() - this.fetchedAt < FRESH_MS) return;
    await this.git('fetch', '-q', 'origin', 'main');
    await this.git('reset', '-q', '--hard', 'origin/main');
    this.fetchedAt = Date.now();
  }

  treeFile(id) {
    if (!TREE_ID.test(id)) throw new InvalidTreeError(`'${id}' is not a valid tree id`);
    return path.join(this.dir, 'trees', `${id}.json`);
  }

  async readTree(id) {
    try {
      return JSON.parse(await readFile(this.treeFile(id), 'utf8'));
    } catch (err) {
      if (err.code === 'ENOENT') return null;
      throw err;
    }
  }

  read(id) {
    return this.exclusive(async () => {
      await this.sync();
      return this.readTree(id);
    });
  }

  // Every action must read as an argument list, and every command still in the
  // store's commands/ must keep an entry. An action's first word is an
  // fzt-automate built-in, a program, or one of those commands; fzt-automate
  // says so when a pick names none of them.
  async checkMenu(tree) {
    const have = new Set((await readdir(path.join(this.dir, 'commands')).catch(() => []))
      .filter(f => f.endsWith('.ps1')).map(f => f.slice(0, -4)));
    const used = new Set();
    const problems = [];
    for (const [line, where] of menuActions(tree)) {
      const args = splitArgs(line);
      if (args === null) problems.push(`${where}: a quote in its action is never closed`);
      else if (args.length) used.add(args[0]);
      if (INSTALL_PATH.test(line)) {
        problems.push(`${where}: its action names a home-sync install path; use tool:<name>, or tool:<name>/<file>, so home-sync's list stays the one place a tool's program is named`);
      }
    }
    for (const cmd of have) {
      if (!used.has(cmd)) problems.push(`'${cmd}' would have no menu entry`);
    }
    if (problems.length) throw new InvalidTreeError(problems.join('; '));
  }

  // Saves tree as the next version of id. baseVersion must be the current version, or
  // ConflictError carries the current tree instead. Only a tree that was never saved takes a
  // save without one: a page that has read nothing yet doesn't know what it would replace.
  write(id, tree, baseVersion, author) {
    return this.exclusive(async () => {
      for (let attempt = 1; ; attempt++) {
        await this.sync(true);
        const current = await this.readTree(id);
        const currentVersion = current?.version || 0;
        const noVersion = baseVersion === undefined || baseVersion === null;
        if (noVersion && current) {
          throw new ConflictError(current, `Not saved: the saved list (version ${currentVersion}) was never read here, and this would have replaced it.`);
        }
        if (!noVersion && baseVersion !== currentVersion) {
          throw new ConflictError(current);
        }
        if (id.endsWith('-menu')) await this.checkMenu(tree);
        const doc = { version: currentVersion + 1, updatedAt: new Date().toISOString(), tree };
        // Until the push is through, the clone holds what isn't saved: the next read must fetch first.
        this.fetchedAt = 0;
        await mkdir(path.join(this.dir, 'trees'), { recursive: true });
        await writeFile(this.treeFile(id), `${JSON.stringify(doc, null, 2)}\n`);
        await this.git('add', `trees/${id}.json`);
        await this.git('commit', '-q', '--author', `${author.name} <${author.email}>`, '-m', `Update ${id} to v${doc.version}`, '-m', `Saved through fzt-frontend by ${author.sub}.`);
        try {
          await this.git('push', '-q', 'origin', 'HEAD:main');
          this.fetchedAt = Date.now();
          return doc;
        } catch (err) {
          // Someone else pushed first: start again from their main.
          if (attempt >= PUSH_ATTEMPTS) throw err;
        }
      }
    });
  }
}
