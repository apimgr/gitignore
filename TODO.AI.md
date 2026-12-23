# AI Implementation TODO

- [ ] Rerun `tests/incus.sh openrc` when Incus guest egress is restored. On 2026-12-23, retries could not reach public DNS (`1.1.1.1`) or the managed bridge resolver (`10.160.200.1`); the latest retry failed resolving `dl-cdn.alpinelinux.org` while fetching the Alpine package index. The managed bridge is configured with NAT, but changing host networking is outside this project task.
