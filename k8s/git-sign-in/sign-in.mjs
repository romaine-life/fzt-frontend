// git's credential helper for the tree store. No token is stored: Kubernetes signs who this pod
// is, OpenBao takes that for its role and signs a token of five minutes, which lets git read and
// write romaine-life/at and nothing else. On any fault it answers nothing, says why without the
// token, and git fails.
import { readFile } from 'node:fs/promises';

const bao = process.env.BAO_ADDR || 'https://bao.home.romaine.life';
const role = 'forgejo-start-page';

async function ask(path, options) {
  const res = await fetch(`${bao}/v1/${path}`, { ...options, signal: AbortSignal.timeout(10_000) });
  if (!res.ok) throw new Error(`OpenBao answered ${res.status} to ${path}`);
  return res.json();
}

if (process.argv[2] === 'get') {
  try {
    const jwt = (await readFile(process.env.BAO_JWT_FILE || '/run/bao/token', 'utf8')).trim();
    const login = await ask('auth/kubernetes/login', { method: 'POST', body: JSON.stringify({ role, jwt }) });
    const { data } = await ask(`identity/oidc/token/${role}`, { headers: { 'X-Vault-Token': login.auth.client_token } });
    process.stdout.write(`username=start-page\npassword=${data.token}\n`);
  } catch (err) {
    console.error(`no sign-in for the tree store: ${err.message}`);
    process.exitCode = 1;
  }
}
