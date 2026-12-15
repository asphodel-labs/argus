```toml
key = "map-styx-path"
kind = "map"
version = "v-1cd969001d8add69"
state = "active"
seq = 1
author = "worker:work"
human = false
adr = false
title = "The styx repository is not at ../styx from a slot"
short = "Use ~/sources/cm/styx for the styx sources"
at = 1797333191
```

A Ticket that names ../styx means the styx repository next to argus. From a CM slot, ../styx does not exist. The styx sources are at ~/sources/cm/styx (also ~/sources/private/styx, same commit bb992be on 2026-12-15). internal/keymap of argus is a copy of styx tui/keymap with one [normal] table and no modes.
