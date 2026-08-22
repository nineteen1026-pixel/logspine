# logspine

A journaled, segment-based log spine with pluggable retention, replication,
and quorum policies. Written in pure Go 1.22, no external dependencies.

## Build & Run

See `BENZHI_README.md` for standard build, run, and test commands.

The repository root also contains the required `benzhi.Dockerfile`,
`build_benzhi_docker.sh`, and `BENZHI_README.md` files. Before delivery, run
`./v6.sh precheck`, `./v6.sh initpush <repo-name>`, and `./v6.sh docker`.
