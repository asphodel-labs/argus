CLI help omits the Shift+P example

Follow-up of pragent#01 after its review in main (commit 4072427c869f404147593448deb83c0dfca48558).

Criteria:
1. Fixed: [low] cmd/argus/main.go:191 — The usage function prints only the command syntax and flag defaults. The specification requires CLI help and README to include the Shift+P custom-command example. Add the documented [[commands]] example with run = "argus pr -agent pi {{.URL}}" to the help output and assert its presence in TestPRAgent.
2. Fixed: criterion 5 not met: Update README and usage with the default, supported agents, mode behavior and a Shift+P [[commands]] example using `run = "argus pr -agent pi {{.URL}}"`. Verify the documented example in the template test.