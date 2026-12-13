# Third-Party Notices

PeerPolis Music is distributed under the GNU General Public License v3.0 or
later (see `README.md` → License). It links the following third-party modules;
their licenses are reproduced under `third_party/`.

| Module | Version | License | Used for |
| :--- | :--- | :--- | :--- |
| [`github.com/vishen/go-chromecast`](https://github.com/vishen/go-chromecast) | `v0.3.5-0.20261012194523-17b10a3630ac` | Apache-2.0 (`third_party/go-chromecast/LICENSE`) | CASTV2 transport, framing and payload schema for Chromecast casting (UI M66.1) |
| [`github.com/libp2p/zeroconf/v2`](https://github.com/libp2p/zeroconf) | `v2.2.0` | MIT (`third_party/libp2p-zeroconf/LICENSE`) | mDNS discovery of Chromecast devices (UI M66.1) |
| [`github.com/zalando/go-keyring`](https://github.com/zalando/go-keyring) | `v0.2.8` | MIT | OS keyring storage for scrobbling session keys/tokens (UI M79); pure Go, no CGo |
| [`github.com/godbus/dbus/v5`](https://github.com/godbus/dbus) | `v5.2.2` | BSD-2-Clause | Secret Service transport used by `go-keyring` on Linux/BSD (UI M79) |

All licenses above are compatible with the project's GPL-3.0-or-later terms. The
Apache-2.0 notice and license text are retained in full; no modifications are
made to the upstream modules, which are consumed as unmodified Go dependencies.
