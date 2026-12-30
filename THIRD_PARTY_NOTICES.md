# Third-party notices

TermClash itself is licensed under the Apache License 2.0; see [LICENSE](LICENSE).
Release bundles built with `make bundle` also contain the unmodified official
binaries of two independent proxy cores. Those cores remain under their own
licenses and are not covered by TermClash's Apache-2.0 license.

## Bundled proxy cores

### Mihomo v1.19.35 — GPL-3.0

- Project: MetaCubeX/mihomo — <https://github.com/MetaCubeX/mihomo>
- License: GNU General Public License version 3 (`licenses/GPL-3.0.txt`)
- Exact corresponding source: <https://github.com/MetaCubeX/mihomo/archive/refs/tags/v1.19.35.tar.gz>
- Linux amd64 release asset:
  `mihomo-linux-amd64-v1.19.35.gz`, SHA-256
  `1230ba33f77f9da3a79583a4ebaacf12c4fb61884a4e9f178e96ced3f685f72a`
- Linux arm64 release asset:
  `mihomo-linux-arm64-v1.19.35.gz`, SHA-256
  `c905e5b269be631c0b0335ea23e26693d168f01ffc6bedcd818f6e7fa86fcf94`

Mihomo is developed by MetaCubeX and contributors. The binaries are downloaded
unmodified from the official GitHub release and repackaged as-is.

### sing-box v1.14.10 — GPL-3.0 with additional terms

- Project: SagerNet/sing-box — <https://github.com/SagerNet/sing-box>
- License: GNU General Public License version 3 or later, plus the additional
  term that no derivative work may use the name or imply association with the
  application without prior consent. The upstream notice is reproduced in
  `licenses/sing-box-LICENSE.txt`; the full GPL-3.0 text is in
  `licenses/GPL-3.0.txt`.
- Exact corresponding source: <https://github.com/SagerNet/sing-box/archive/refs/tags/v1.14.10.tar.gz>
- Linux amd64 release asset:
  `sing-box-1.14.10-linux-amd64.tar.gz`, SHA-256
  `735c69efe07748af75f29ab5cb6c75b233980cc8591cb8439b037e2d1d1d00ef`
- Linux arm64 release asset:
  `sing-box-1.14.10-linux-arm64.tar.gz`, SHA-256
  `93eb704158172adbc85b44670a3dc547db43efd4613a99400e84fdc079de7578`

sing-box is developed by nekohasekai / SagerNet contributors. The binaries are
downloaded unmodified from the official GitHub release and repackaged as-is.

The pinned versions, upstream download URLs and digests used by the build are
also recorded in `packaging/cores.lock.json` in the source repository.

## Go libraries linked into TermClash

The statically linked TermClash binaries include the following Go modules.
Their license texts are shipped in the `licenses/` directory of this bundle.

| Module | Version | License | License files |
| --- | --- | --- | --- |
| `golang.org/x/term` | v0.43.0 | BSD-3-Clause | `licenses/x-term-LICENSE.txt`, `licenses/x-term-PATENTS.txt` |
| `golang.org/x/sys` | v0.44.0 | BSD-3-Clause | `licenses/x-sys-LICENSE.txt`, `licenses/x-sys-PATENTS.txt` |
| `gopkg.in/yaml.v3` | v3.0.1 | MIT and Apache-2.0 (dual) | `licenses/yaml.v3-LICENSE.txt`, `licenses/yaml.v3-NOTICE.txt` |

Exact dependency versions are recorded in the source repository's `go.mod` and
`go.sum`.

## FlClash design credit (not a bundled dependency)

The TUI's information architecture and card-based visual language were inspired
by FlClash — <https://github.com/concord-net/FlClash> (GPL-3.0). No FlClash
source code, icons, fonts, images or other assets are included in this product
or its release bundles. The TermClash TUI is an independent Go implementation.

## Source availability

The exact upstream source for the bundled core versions can be obtained from
the tag archives linked above. TermClash's own source is available from the
TermClash repository. For license questions about a bundled core, please refer
to that upstream project and the applicable license text.
