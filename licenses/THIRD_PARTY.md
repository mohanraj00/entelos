# Third-party source and notices

Project source uses [Apache-2.0](../LICENSE), with project attribution in [NOTICE](../NOTICE). This does not replace any dependency licence or notice.

This source-only reference does not vendor dependencies or distribute compiled binaries. The Go lockfiles select the runtime closure. The observed upstream license texts are retained below. They keep their own terms.

| Module | Version | Observed license | Retained text |
|---|---|---|---|
| cel.dev/cel-go | v0.32.0 | Apache-2.0 | [license](dependencies/cel.dev__cel-go__LICENSE.txt) |
| cel.dev/expr | v0.25.3 | Apache-2.0 | [license](dependencies/cel.dev__expr__LICENSE.txt) |
| github.com/antlr4-go/antlr/v4 | v4.13.1 | BSD-style; retained license digest identifies exact text | [license](dependencies/github.com__antlr4-go__antlr__v4__LICENSE.txt) |
| go.yaml.in/yaml/v3 | v3.0.4 | MIT and Apache-2.0 by file; see upstream LICENSE | [license](dependencies/go.yaml.in__yaml__v3__LICENSE.txt) |
| golang.org/x/exp | v0.0.0-20240823005443-9b4947da3948 | BSD-style; retained license digest identifies exact text | [license](dependencies/golang.org__x__exp__LICENSE.txt) |
| google.golang.org/genproto/googleapis/api | v0.0.0-20240826202546-f6391c0de4c7 | Apache-2.0 | [license](dependencies/google.golang.org__genproto__googleapis__api__LICENSE.txt) |
| google.golang.org/genproto/googleapis/rpc | v0.0.0-20240826202546-f6391c0de4c7 | Apache-2.0 | [license](dependencies/google.golang.org__genproto__googleapis__rpc__LICENSE.txt) |
| google.golang.org/protobuf | v1.36.10 | BSD-style; retained license digest identifies exact text | [license](dependencies/google.golang.org__protobuf__LICENSE.txt) |
| go.yaml.in/yaml/v3 | v3.0.4 | NOTICE attribution | [license](dependencies/go.yaml.in__yaml__v3__NOTICE.txt) |

The author CLI is fetched separately from its pinned public repository, which retains its Apache-2.0 license and dependency notices. Its source and binaries are not in this tree.

The optional approval dashboard uses the mugham UI kit, tag `v1.1.0` (commit `b9a28931e47b7ec420e7a79315f3dd4faa58b1e5`), licence Apache-2.0. The kit has no runtime dependency. `examples/approval-dashboard/run.py` fetches it from its public repository into the work directory and copies its `LICENSE` with it into the served site. Its source is not in this tree.

The groundgate seam test uses groundgate 1.1.0, licence Apache-2.0, from PyPI. [`tests/groundgate-seam/requirements.txt`](../tests/groundgate-seam/requirements.txt) pins the wheel and the sdist by hash. `verify.py` installs the wheel in a virtual environment in the work directory, with no dependencies. The package is not in this tree, and this project does not distribute it.

The nookku seam test uses nookku 1.1.0, licence Apache-2.0, from PyPI. [`tests/nookku-seam/requirements.txt`](../tests/nookku-seam/requirements.txt) pins the wheel by hash. `verify.py` installs the wheel in a virtual environment in the work directory, with no dependencies. The package is not in this tree, and this project does not distribute it.

The optional kind seam test of the agent step adapter uses the koodam release v0.7.3, licence Apache-2.0, from its public OCI registry. [`examples/agent-step-koodam/kind/pins.env`](../examples/agent-step-koodam/kind/pins.env) pins the chart, the koodam image, the kind node image and the image of the test agent (curl, licence curl) by digest. The chart installs the koodam controller and its own pinned images of LiteLLM and PostgreSQL in the test cluster. The [Kind seam](../.github/workflows/kind-seam.yml) workflow runs this test. None of these files is in this tree, and this project does not distribute them.

## Experimental SQLite adapter

The lifecycle module selects this dependency graph. The default build does not link the driver. The upstream SQLite notice lists the bundled sources, including the public-domain SQLite 3.54.1 engine and the optional MIT-licensed SQLite Vec extension. The adapter imports the driver only.

| Module | Version | Observed license | Retained text |
|---|---|---|---|
| github.com/dustin/go-humanize | v1.1.0 | MIT | [license](dependencies/github.com__dustin__go-humanize__LICENSE.txt) |
| github.com/google/pprof | v0.0.0-20261016150608-1facf8f91b50 | Apache-2.0 and BSD-2-Clause | [license](dependencies/github.com__google__pprof__LICENSE.txt), [third_party/svgpan/LICENSE](dependencies/github.com__google__pprof__third_party__svgpan__LICENSE.txt) |
| github.com/google/uuid | v1.6.0 | BSD-3-Clause | [license](dependencies/github.com__google__uuid__LICENSE.txt) |
| github.com/hashicorp/golang-lru/v2 | v2.0.7 | MPL-2.0 and BSD-3-Clause | [license](dependencies/github.com__hashicorp__golang-lru__v2__LICENSE.txt), [simplelru/LICENSE_list](dependencies/github.com__hashicorp__golang-lru__v2__simplelru__LICENSE_list.txt) |
| github.com/mattn/go-isatty | v0.0.24 | MIT | [license](dependencies/github.com__mattn__go-isatty__LICENSE.txt) |
| github.com/ncruces/go-strftime | v1.1.0 | MIT | [license](dependencies/github.com__ncruces__go-strftime__LICENSE.txt) |
| github.com/remyoudompheng/bigfft | v0.0.0-20230129092748-24d4a6f8daec | BSD-3-Clause | [license](dependencies/github.com__remyoudompheng__bigfft__LICENSE.txt) |
| golang.org/x/mod | v0.42.0 | BSD-3-Clause | [license](dependencies/golang.org__x__mod__LICENSE.txt) |
| golang.org/x/sync | v0.24.0 | BSD-3-Clause | [license](dependencies/golang.org__x__sync__LICENSE.txt) |
| golang.org/x/sys | v0.49.0 | BSD-3-Clause | [license](dependencies/golang.org__x__sys__LICENSE.txt) |
| golang.org/x/tools | v0.52.0 | BSD-3-Clause | [license](dependencies/golang.org__x__tools__LICENSE.txt) |
| modernc.org/cc/v4 | v4.30.6-0.20261101114202-1b9d1a076f6b | BSD-3-Clause | [license](dependencies/modernc.org__cc__v4__LICENSE.txt) |
| modernc.org/ccgo/v4 | v4.38.1 | BSD-3-Clause | [license](dependencies/modernc.org__ccgo__v4__LICENSE.txt) |
| modernc.org/fileutil | v1.4.0 | BSD-3-Clause | [license](dependencies/modernc.org__fileutil__LICENSE.txt), [storage/LICENSE](dependencies/modernc.org__fileutil__storage__LICENSE.txt), [falloc/LICENSE](dependencies/modernc.org__fileutil__falloc__LICENSE.txt), [hdb/LICENSE](dependencies/modernc.org__fileutil__hdb__LICENSE.txt) |
| modernc.org/gc/v2 | v2.6.5 | BSD-3-Clause | [license](dependencies/modernc.org__gc__v2__LICENSE.txt) |
| modernc.org/gc/v3 | v3.2.0 | BSD-3-Clause | [license](dependencies/modernc.org__gc__v3__LICENSE.txt), [GO-LICENSE](dependencies/modernc.org__gc__v3__GO-LICENSE.txt) |
| modernc.org/goabi0 | v0.2.0 | BSD-3-Clause | [license](dependencies/modernc.org__goabi0__LICENSE.txt) |
| modernc.org/libc | v1.80.1 | BSD-3-Clause and MIT notices | [license](dependencies/modernc.org__libc__LICENSE.txt), [LICENSE-3RD-PARTY.md](dependencies/modernc.org__libc__LICENSE-3RD-PARTY.txt) |
| modernc.org/mathutil | v1.7.1 | BSD-3-Clause | [license](dependencies/modernc.org__mathutil__LICENSE.txt), [mersenne/LICENSE](dependencies/modernc.org__mathutil__mersenne__LICENSE.txt) |
| modernc.org/memory | v1.12.1 | BSD-3-Clause and logo attribution | [license](dependencies/modernc.org__memory__LICENSE.txt), [LICENSE-GO](dependencies/modernc.org__memory__LICENSE-GO.txt), [LICENSE-MMAP-GO](dependencies/modernc.org__memory__LICENSE-MMAP-GO.txt), [LICENSE-LOGO](dependencies/modernc.org__memory__LICENSE-LOGO.txt) |
| modernc.org/opt | v0.2.0 | BSD-3-Clause | [license](dependencies/modernc.org__opt__LICENSE.txt) |
| modernc.org/sortutil | v1.2.1 | BSD-3-Clause | [license](dependencies/modernc.org__sortutil__LICENSE.txt) |
| modernc.org/sqlite | v1.63.0 | BSD-3-Clause | [license](dependencies/modernc.org__sqlite__LICENSE.txt), [LICENSE-SQLITE](dependencies/modernc.org__sqlite__LICENSE-SQLITE.txt), [LICENSE-SQLITE_VEC](dependencies/modernc.org__sqlite__LICENSE-SQLITE_VEC.txt), [LICENSE-3RD-PARTY.md](dependencies/modernc.org__sqlite__LICENSE-3RD-PARTY.txt) |
| modernc.org/strutil | v1.2.1 | BSD-3-Clause | [license](dependencies/modernc.org__strutil__LICENSE.txt) |
| modernc.org/token | v1.1.0 | BSD-3-Clause | [license](dependencies/modernc.org__token__LICENSE.txt) |

## CI tools

The [Claude review](../.github/workflows/claude-review.yml) and [CI](../.github/workflows/ci.yml) workflows each download one tool on the GitHub runner. The tools are not in this tree, and this project does not distribute them.

| Package | Version | Observed license | Use |
|---|---|---|---|
| @anthropic-ai/claude-code-linux-x64 | 2.1.319 | Proprietary. The package `LICENSE.md` says "All rights reserved" and points to the Anthropic legal agreements at https://code.claude.com/docs/en/legal-and-compliance. | The workflow checks the SHA-512 value of the package, then runs the CLI on the runner with the owner's OAuth token. |
| actionlint (rhysd/actionlint, linux_amd64 release archive) | 1.7.7 | MIT. The `LICENSE.txt` of the release archive says "the MIT License", Copyright (c) 2021 rhysd. | The `actionlint` job of the CI workflow checks the SHA-256 value of the archive, then parses each workflow. It gets no secret. |
| kind (`kind-linux-amd64`) | v0.33.0 | Apache-2.0 | The Kind seam workflow checks the SHA-256 value before it runs this binary. |
| `azure/setup-helm` | v5.0.1 | MIT | The Kind seam workflow pins this action by commit SHA. The action installs `helm` v4.2.3, licence Apache-2.0. |

The Apache-2.0 licence of this project does not apply to this tool. The owner's account agreement with Anthropic controls its use. If a workflow changes the version of a tool, change its row too.

Before distributing any binary, enumerate its actual linked dependencies and retain required license/NOTICE/copyright material. That includes any optional tool binary selected for distribution. A source-only reference is not permission to omit upstream notices from a later binary release.

Python standard-library and system Git are prerequisites, not bundled software. The workflow/schema sources are credited in docs/PROVENANCE.md; provider schemas and native Tekton code are not copied.

## PostgreSQL adapter

The separate module `src/lifecycle-core/pgstore` selects this dependency graph. Its `go.sum` pins each module. The lifecycle module and the default build do not import it. The adapter build also links the lifecycle module and the modules of the first table. It does not link the SQLite driver.

| Module | Version | Observed license | Retained text |
|---|---|---|---|
| github.com/jackc/pgpassfile | v1.0.0 | MIT | [license](dependencies/github.com__jackc__pgpassfile__LICENSE.txt) |
| github.com/jackc/pgservicefile | v0.0.0-20240606120523-5a60cdf6a761 | MIT | [license](dependencies/github.com__jackc__pgservicefile__LICENSE.txt) |
| github.com/jackc/pgx/v5 | v5.13.0 | MIT | [license](dependencies/github.com__jackc__pgx__v5__LICENSE.txt) |
| github.com/jackc/puddle/v2 | v2.2.3 | MIT | [license](dependencies/github.com__jackc__puddle__v2__LICENSE.txt) |
| golang.org/x/sync | v0.24.0 | BSD-3-Clause | [license](dependencies/golang.org__x__sync__LICENSE.txt) |
| golang.org/x/text | v0.41.0 | BSD-3-Clause | [license](dependencies/golang.org__x__text__LICENSE.txt) |
