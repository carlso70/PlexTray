$ErrorActionPreference = "Stop"

$env:GOOS = "windows"
$env:GOARCH = "amd64"
$env:CGO_ENABLED = "0"

Write-Host "Running tests..."
go test -count=1 ./...

Write-Host "Building PlexTray.exe..."
go build -ldflags="-H windowsgui" -o PlexTray.exe ./cmd/plextray

Write-Host "Done: $((Get-Item PlexTray.exe).FullName)"
