# fzt-frontend

Canonical menu and bookmark tree API, home-only at
<https://fzt-frontend.home.romaine.life>. Work: [FORGEJO-6](https://openproject.home.romaine.life/wp/FORGEJO-6),
service project [FZTF](https://openproject.home.romaine.life/projects/FZTF).
It is a cluster service outside ordos's world (kb world-members-no-cluster-images,
[ORD-81](https://openproject.home.romaine.life/wp/ORD-81)); the menu's client half, the
Rust crate this repository held as `rust/` until then, is fzt-automate's `frontend`
module ([ORD-80](https://openproject.home.romaine.life/wp/ORD-80)).
Forgejo is the repository and release authority, and GitHub is a push mirror.

The backend verifies two kinds of token. Browsers present auth.romaine.life JWTs,
checked against its JWKS for the first-party issuer, audience and identity claims.
Home machines present OpenBao tokens for role fzt-frontend, checked against OpenBao's
published keys alone, so no cloud is in their path. A machine may write only its
explicit owner's menu, bookmarks and `<owner>-ix`, and its writes record it as the Git author.
`<owner>-ix` is the menu ix shows (ix/outside `src/menu_line.c`): its entries run ix's own tools, so it is a tree
beside the at menu, and the rule that every command in at has an entry isn't for it. Its links are the bookmarks.
auth.romaine.life signs in people only: its machine, service and device tokens are
refused. The access log's `caller=` names each request's token kind.
It does not issue credentials or have a browser login UI. /health is the
unauthenticated operational probe; /fzt/tree/:id requires authentication.
The homepage supplies auth.romaine.life's JWT and the CLI an OpenBao home token.

Every successful write commits `trees/<id>.json` to romaine-life/at by git over HTTPS at
`forgejo.romaine.life`: the name that goes to whoever leads the code, Forgejo or ix. When it
is turned from one to the other the pod needs nothing: its next fetch takes the new side's
main, and a save from an older version is refused as a conflict. So is one from a page that hasn't
read the list since it was opened and so names no version (in images after v0.1.125; until then
that one replaces what is saved, so nobody edits before a read was answered). If the side that answers
hasn't the repo, or refuses the sign-in, nothing is saved on the other side, but only a save
says so on the page. **A read that fails shows nothing:** the page goes on with the bookmarks
the browser kept, /health stays 200 and no alarm comes. So before the name is turned to ix,
romaine-life/at has to be in ix, take a push there and accept this pod's sign-in, and
**its main has to be the same commit on both sides** (`git ls-remote <address> main`): the pod
takes whatever main answers, so an older copy shows without the latest bookmarks and looks well.
The same goes for turning it back. After the turn someone looks that the pod's log has a tree
read answered with 200 or 304 (304, unchanged, is the usual answer; a failed read is a 500), and
that main is still that commit or a later one.
Optimistic versions, push-race retries and menu invariants remain enforced.

## Deploy and publish

**While CI is off** the image is made by hand: `image/make.sh romaine-life/fzt-frontend main <next version>`
in nelsong6/home-cluster (its README, "A web image by hand"). Its last line is what goes in `image` in
`k8s/deployment.yaml`; pushed to main, Argo CD brings it. Then tag the built commit with that version. With CI on:

After merging a green PR, the Forgejo CI builds and smoke-tests the real image,
publishes it under artifacts.home.romaine.life/romaine-life/fzt-frontend with the next
v0.1.N tag. `k8s/deployment.yaml` pins the tested
release by tag and digest. The same run opens a PR moving the pin to the new tag, with the
digest the registry holds for it, and has Forgejo merge it
once its checks pass, so a release deploys itself (auth's pattern); it pushes with a
short-lived token from the job's identity (pipeline-templates actions/forgejo-token). Deployment and documentation changes run
the checks without publishing another application release. No image is published to
GitHub, ghcr or Azure ACR.

It runs on the home cluster (nelsong6/home-cluster, HOMEINFRA-1), whose Argo CD syncs
`k8s/` from main. A new release starts its pod and waits for it to answer `/health`
before stopping the old one. The home name, fzt-frontend.home.romaine.life, points at
the cluster in the NAS's DNS Server, and the cluster's gateway serves it with the
`*.home.romaine.life` certificate. No public DNS record or router forward is needed.

Its git signs in with nothing stored (`k8s/git-sign-in/`): Kubernetes signs who the pod is,
OpenBao's role `forgejo-start-page` takes that and signs a token of five minutes, which Forgejo
takes as its account `start-page`, which may write romaine-life/at alone (nelsong6/openbao;
nelsong6/forgejo `k8s/configure.sh`). ix has to take the same token for the same repo.
**So every read and save needs `bao.home.romaine.life` to answer,** and a pod that starts needs it
too: it tries again until then. While it doesn't answer, saves fail, reads fail as above, and
nothing is lost. Today OpenBao answers there. Should it sleep one day while ix leads, ix has to
answer at that name for this pod as well: `auth/kubernetes/login` for the role
`forgejo-start-page`, and `identity/oidc/token/forgejo-start-page`. The pod itself changes nothing.
The old way, a deploy key over SSH, is only for while Forgejo leads: going back to it with ix
leading saves past ix again. Its key stays (`k8s/secrets.yaml`, OpenBao's
`secret/services/fzt-frontend`, romaine-life/at's deploy keys) until this pod has read and saved,
so the pod before it can start again.
The image pulls with an hour's token OpenBao
signs, which External Secrets refreshes into `forgejo-registry` (nelsong6/home-cluster's
ClusterGenerator `forgejo-image-pull`; no registry token is stored, BAO-15).
The clone lies in /tmp and is made anew on every start.
There is no durable service state beyond at: nas-backup's Forgejo job backs
up repositories.

The route's annotations are its down alert: the NAS's `homesvc health` checks
/health each minute and alerts through ntfy. Its logs are in the pile:
`search logs <words> --pc cluster --app fzt-frontend`.

The main publishing job signs in to Forgejo's registry with its own short-lived job token,
which nelson's Forgejo integration ci-image-publish takes for the suites' release workflow on
main (write:package; nelsong6/forgejo README, Package sign-in). No registry token is stored
anywhere (BAO-15).

## Development

Use a local git store with STORE_REPO and STORE_DIR. For SSH, also set
STORE_DEPLOY_KEY_FILE to an authorized key; the checked-in host pin is mandatory.
Set PORT if needed. backend/server.js starts the service; npm test in backend
runs the store tests. CI runs the no-HS256 guard, backend tests,
and the container build/smoke gate on the home runners.

## Retiring AKS (FORGEJO-6)

After the home URL passed a real fzt-automate sync and a write/revert to Forgejo at,
this change removes the Kubernetes chart. infra-bootstrap removes its Argo Application
and Azure CI identity while preserving the GitHub push-mirror repository. The old
GitHub deploy key on at and old ACR image repository are retired after that proof.

The runtime Azure stack is kept as an empty retirement configuration against its
existing state. From a merged checkout with the operator's existing az login:

```powershell
cd infra
tofu init
tofu plan -parallelism=4 '-out=retire.tfplan'
tofu apply -parallelism=4 retire.tfplan
```

The reviewed plan must destroy only the old fzt-frontend UAMI, its federated
credential, Key Vault and Key Vault role assignment, and create nothing. Shared
Azure resources and the git-backed trees are outside this state. The empty state
remains an audit record. Normal Key Vault soft-delete retention applies.
