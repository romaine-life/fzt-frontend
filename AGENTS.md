# fzt-frontend

Read `CLAUDE.md` for the project architecture and domain notes.

## CI and releases

CI comes from pipeline-templates' suites (its topics): Rust tests on Linux and Windows, the
backend's tests and HS256 guard (`npm run lint`), the k8s/ manifests, and on a PR the image
built and run with `--self-test`. `pull-request check` runs the same checks locally, except the image,
which the PR builds. Each merge that changes the crate, the backend or the Dockerfile
releases v0.1.N: the tag and source, the image under the same tag, and the pin PR.
