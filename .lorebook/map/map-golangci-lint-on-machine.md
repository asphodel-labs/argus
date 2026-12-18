```toml
key = "map-golangci-lint-on-machine"
kind = "map"
state = "active"
version = "v-789ab00c1dfbd699"
seq = 1
author = "worker:fix"
human = false
adr = false
title = "The check line golangci-lint run needs the tool on the daemon PATH"
short = "golangci-lint v2.15.0 is in ~/.local/bin on Machine local"
at = 2026-12-15T11:20:24Z
```

The argus Repository check line 'golangci-lint run ./...' calls the tool directly. The CM daemon runs it with sh and the daemon PATH. Without the tool, the line fails with 'sh: line 1: golangci-lint: command not found', and make lint only prints 'skipped'. On Machine local, golangci-lint v2.15.0 (the pin in .github/workflows/ci.yml) is in ~/.local/bin since 2026-12-15. It was built with 'GOBIN=~/.local/bin go install github.com/golangci/golangci-lint/v2/cmd/golangci-lint@v2.15.0' and Go 1.27.3. Install the same way on a Machine that does not have it.
