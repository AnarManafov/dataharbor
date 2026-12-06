# Release Notes

## v1.3.0 (2026-12-06)

Changelog:
### Added
- add OpenAPI 3.1 specification and contract probe (api) [GH-85] (0787226)
- drain in-flight requests on SIGINT and SIGTERM (server) [GH-84] (5dbdf9d)

### Fixed
- remove data race between startup OIDC check and config re-init (9eab096)
- make InitCmd tests safe to repeat with go test -count=N (config) (7e0672d)
- redact credentials in request logging (logging) [GH-82] (3aab45b)
- stop debug middleware buffering request and response bodies (logging) [GH-83] (a9bc494)

### Documentation
- add CLI design documents and plan (cli) [GH-125] (56198c3)

### Maintenance
- upgrade toolchains, XRootD 6.2.1 and all dependencies (deps) (585b0a7)
- Updated coverage badge. (1db91be)
- Updated coverage badge. (d19a79f)
- Updated coverage badge. (f9250f0)
- Updated coverage badge. (6408b96)
- Updated coverage badge. (6a74e1b)
- upgrade XRootD 6.2.2, Alpine 3.25 and all dependencies (deps) (8f9a931)

