# Release Notes

## v1.4.0 (2026-12-09)

Changelog:
### Added
- use real path segments in browse URLs and add Vitest (web) [GH-132] (5ae03c7)
- add a storage namespace to browse URLs (browse) [GH-132] (65bcf61)

### Fixed
- keep the current directory when a listing fails (web) [GH-132] (f65b57d)
- list a directory once when opening it (web) [GH-132] (f80744e)
- ignore route updates until the initial directory is known (web) [GH-132] (fa08a3e)
- serve the logo from the hashed build output (web) [GH-132] (3f06036)

### Maintenance
- Updated coverage badge. (ee0cb2e)

### Tests
- cover directory loading in the browse view (web) [GH-132] (968421f)

