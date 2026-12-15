# Software bill of materials

CycloneDX 1.6 documents of what each shipped artefact contains:

| File | Contents | Generated with |
| --- | --- | --- |
| `pulse-server.cdx.json` | Go modules linked into `pulse-server` | `cyclonedx-gomod` v1.12.0 |
| `pulse-agent.cdx.json` | Go modules linked into `pulse-agent` | `cyclonedx-gomod` v1.12.0 |
| `dashboard.cdx.json` | npm packages in the dashboard bundle embedded in `pulse-server` (production dependencies only) | `@cyclonedx/cyclonedx-npm` 7.0.1 |

The Go documents were produced on Windows, so they list the modules of the
Windows build; the agent's Linux and macOS builds use the same gopsutil
module without the Windows-only `go-ole` and `wmi`.

To regenerate:

```powershell
go run github.com/CycloneDX/cyclonedx-gomod/cmd/cyclonedx-gomod@v1.12.0 app -json -licenses -output docs/sbom/pulse-server.cdx.json -main cmd/server .
go run github.com/CycloneDX/cyclonedx-gomod/cmd/cyclonedx-gomod@v1.12.0 app -json -licenses -output docs/sbom/pulse-agent.cdx.json -main cmd/agent .
cd web; npx @cyclonedx/cyclonedx-npm@7.0.1 --omit dev --spec-version 1.6 --output-format JSON --output-file ../docs/sbom/dashboard.cdx.json
```
