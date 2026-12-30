# 01-wire: tasks

Tick each when its code and tests are in. Step C1 in CLI.md.

- [ ] C1.1 Create the wire module (wire/go.mod, no dependencies) from the reference
- [ ] C1.2 Move step one's login types into wire and make internal/api/types.go aliases
- [ ] C1.3 Add the step two payloads, including RepoRef.ReleasePattern, Filter.AllModules, Filter.Untagged, Match.Warning, the reasons and the error codes; Version 1 and the X-Specpin-Wire header name
- [ ] C1.4 Choose how the server's build finds the module (go-import tag on specpin.dev, or a GitHub path) and write it in IMPLEMENTATION.md (open question 6)
- [ ] C1.5 Tag wire separately (wire/v0.1.0) when Aashu says, so the server pins it
- [ ] C1.6 Tests: TestJSONNames

Done when: the "Done when" check in IMPLEMENTATION.md holds.
