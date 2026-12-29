import { Router } from 'express';
import { ConflictError, InvalidTreeError } from '../store.js';
import { errorText, outside, log } from '../log.js';

/**
 * Creates the unified fzt-frontend tree routes.
 *
 * Every tree is an entity with a flat string id (e.g. `<sub>-menu`,
 * `<sub>-bookmarks`, `google`). No namespace, no ACL scoping — any
 * authenticated caller can read/write any tree. Identity-based scoping
 * is enforced client-side by choosing which ids to fetch/save.
 *
 * Trees live in the romaine-life/at repo as trees/<id>.json
 * ({ version, updatedAt, tree }); each save is a commit to its main that
 * bumps `version` by 1. A menu save must keep the store's invariants:
 * every entry runs a command the store has, and every command keeps an entry.
 *
 * Refs within a tree use the shape `{ ref: "<treeId>" }`, optionally
 * labelled with their own `name`, `description` and `tags`, which win
 * over the referenced tree's (the at menu's `links` folder is the
 * bookmarks tree, labelled; AT-9). The GET handler recursively expands
 * them (cycle-guarded, depth-limited), tagging resolved nodes with
 * `_ref`/`_refVersion`/`_refLabel` so PUT can strip them back to
 * pointer form, label kept. A referenced tree's empty folders (devctl's
 * dev-environments with nothing running) are left out of the expansion. Cross-tree writes are NOT performed — if
 * a caller wants to edit a referenced tree, they PUT that tree's id
 * directly (see fzt-frontend#4).
 *
 * @param {{
 *   requireAuth: Function,
 *   store: import('../store.js').Store,
 * }} opts
 */
export function createFztFrontendRoutes({ requireAuth, store }) {
  const router = Router();

  const MAX_REF_DEPTH = 10;
  // The keys a ref may carry besides `ref`: its own label in the tree that holds it.
  const REF_LABEL_KEYS = ['name', 'description', 'tags'];

  // A folder with nothing in it and nothing to run, dropped from an expansion: a
  // menu reads a childless leaf as a command named after it.
  function withoutEmptyFolders(items) {
    return items.filter(item => !(item && typeof item === 'object'
      && Array.isArray(item.children) && item.children.length === 0
      && !item.action && !item.url && item.ref === undefined && item._ref === undefined));
  }

  // A machine's: its owner's menu and bookmarks, and <owner>-ix, the menu ix itself shows.
  function canWriteTree(actor, id) {
    if (actor?.purpose !== 'machine') return true;
    const owner = actor.apps?.fzt?.owner_sub;
    return typeof owner === 'string' && owner !== '' && ['menu', 'bookmarks', 'ix'].some(which => id === `${owner}-${which}`);
  }

  async function resolveRefs(items, visited = new Set()) {
    if (!Array.isArray(items)) return items;
    const out = [];
    for (const item of items) {
      if (!item || typeof item !== 'object') {
        out.push(item);
        continue;
      }
      const keysWithoutError = Object.keys(item).filter(k => k !== '_refError');
      if (typeof item.ref === 'string' && keysWithoutError.every(k => k === 'ref' || REF_LABEL_KEYS.includes(k))) {
        const labelKeys = keysWithoutError.filter(k => k !== 'ref');
        if (visited.has(item.ref) || visited.size >= MAX_REF_DEPTH) {
          out.push({ ...item, _refError: true });
          continue;
        }
        let target = null;
        try {
          target = await store.read(item.ref);
        } catch (err) {
          if (!(err instanceof InvalidTreeError)) throw err;
        }
        if (!target) {
          out.push({ ...item, _refError: true });
          continue;
        }
        const body = target.tree;
        const resolvedNode = {
          _ref: item.ref,
          _refVersion: target.version,
        };
        if (Array.isArray(body)) {
          const nextVisited = new Set(visited); nextVisited.add(item.ref);
          resolvedNode.children = withoutEmptyFolders(await resolveRefs(body, nextVisited));
        } else if (body && typeof body === 'object') {
          Object.assign(resolvedNode, body);
          if (Array.isArray(body.children)) {
            const nextVisited = new Set(visited); nextVisited.add(item.ref);
            resolvedNode.children = withoutEmptyFolders(await resolveRefs(body.children, nextVisited));
          }
        }
        if (labelKeys.length > 0) {
          for (const k of labelKeys) resolvedNode[k] = item[k];
          resolvedNode._refLabel = labelKeys;
        }
        out.push(resolvedNode);
      } else if (Array.isArray(item.children) && item.children.length > 0) {
        out.push({ ...item, children: await resolveRefs(item.children, visited) });
      } else {
        out.push(item);
      }
    }
    return out;
  }

  function stripRefs(items) {
    if (!Array.isArray(items)) return items;
    return items.map(item => {
      if (!item || typeof item !== 'object') return item;
      if (typeof item._ref === 'string') {
        const pointer = { ref: item._ref };
        if (Array.isArray(item._refLabel)) {
          for (const k of item._refLabel) {
            if (REF_LABEL_KEYS.includes(k) && item[k] !== undefined) pointer[k] = item[k];
          }
        }
        return pointer;
      }
      if (Array.isArray(item.children) && item.children.length > 0) {
        return { ...item, children: stripRefs(item.children) };
      }
      return item;
    });
  }

  // GET /tree/:id — read latest version + resolve refs
  router.get('/tree/:id', requireAuth, async (req, res) => {
    try {
      const { id } = req.params;
      const latest = await store.read(id);
      if (!latest) {
        // Never-saved tree — return empty at v0 so consumers don't branch on 404.
        // A subsequent PUT with baseVersion=0 creates v1.
        return res.json({ id, tree: [], version: 0, updatedAt: null });
      }
      const resolved = await resolveRefs(latest.tree);
      res.json({
        id,
        tree: resolved,
        version: latest.version,
        updatedAt: latest.updatedAt,
      });
    } catch (error) {
      if (error instanceof InvalidTreeError) {
        return res.status(400).json({ error: error.message });
      }
      log.error('tree read failed', { id: outside(req.params.id), error: errorText(error) });
      res.status(500).json({ error: 'Failed to fetch tree', message: error.message });
    }
  });

  // PUT /tree/:id — create new version; body: { tree, baseVersion }
  router.put('/tree/:id', requireAuth, async (req, res) => {
    try {
      const { id } = req.params;
      if (!canWriteTree(req.user, id)) return res.status(403).json({ error: 'Machine has no write grant for this tree' });
      const { tree, baseVersion } = req.body;
      if (tree === undefined || tree === null) {
        return res.status(400).json({ error: 'Request body must contain a tree field' });
      }

      const author = { name: req.user.name || req.user.email, email: req.user.email, sub: req.user.sub };
      const saved = await store.write(id, stripRefs(tree), baseVersion, author);
      res.json({
        id,
        tree: await resolveRefs(saved.tree),
        version: saved.version,
        updatedAt: saved.updatedAt,
      });
    } catch (error) {
      if (error instanceof ConflictError) {
        return res.status(409).json({
          error: 'Conflict detected',
          message: error.message,
          currentTree: error.current ? await resolveRefs(error.current.tree) : [],
          currentVersion: error.current?.version || 0,
        });
      }
      if (error instanceof InvalidTreeError) {
        return res.status(422).json({ error: 'Tree rejected', message: error.message });
      }
      log.error('tree save failed', { id: outside(req.params.id), error: errorText(error) });
      res.status(500).json({ error: 'Failed to save tree', message: error.message });
    }
  });

  return router;
}
