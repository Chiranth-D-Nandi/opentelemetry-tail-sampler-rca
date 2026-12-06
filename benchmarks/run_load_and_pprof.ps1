$ErrorActionPreference = "Continue"
$env:PATH = "C:\Program Files\Go\bin;" + $env:PATH
New-Item -ItemType Directory -Force -Path benchmarks\results | Out-Null

Write-Host "1. Running escape-analysis audit..."
go build -gcflags="-m" ./internal/ingest ./internal/sampler 2>&1 | Out-File -Encoding utf8 benchmarks\results\escape_analysis.txt

Write-Host "2. Building tracepulse and loadgen..."
go build -o benchmarks\results\tracepulse.exe ./cmd/tracepulse
go build -o benchmarks\results\loadgen.exe ./cmd/loadgen

Write-Host "3. Starting TracePulse (128MB buffer, 220MB GOMEMLIMIT)..."
$tp = Start-Process -FilePath benchmarks\results\tracepulse.exe -ArgumentList "--storage=memory","--max-buffer-mb=128","--gomemlimit-mb=220","--assembly-window=2s","--workers=8" -PassThru -NoNewWindow
Start-Sleep -Seconds 2

try {
    Write-Host "4. Running 55k spans/sec sustained load test + pprof..."
    & benchmarks\results\loadgen.exe --sps=55000 --duration=8s --workers=8 --batch-spans=100 --capture-pprof-dir=benchmarks\results --out=benchmarks\results\load_50k.json

    Write-Host "5. Running 120k spans/sec burst load test..."
    & benchmarks\results\loadgen.exe --sps=120000 --duration=4s --workers=12 --batch-spans=200 --out=benchmarks\results\load_burst.json
} finally {
    Stop-Process -Id $tp.Id -Force -ErrorAction SilentlyContinue
}

Write-Host "6. Generating pprof summaries..."
$cpuTop = (go tool pprof -top -nodecount=15 benchmarks\results\cpu.pprof 2>&1) -join "`n"
$heapTop = (go tool pprof -top -nodecount=15 benchmarks\results\heap.pprof 2>&1) -join "`n"
$md = "# TracePulse pprof Analysis (Under 55,000+ spans/sec OTLP gRPC Load)`n`n" +
      "## CPU Profile (``go tool pprof -top benchmarks/results/cpu.pprof``)`n``````n$cpuTop`n```````n`n" +
      "## Heap Profile (``go tool pprof -top benchmarks/results/heap.pprof``)`n``````n$heapTop`n```````n"
Set-Content -Path benchmarks\results\pprof_summary.md -Value $md -Encoding utf8

Write-Host "7. Validating K8s Kustomize manifests..."
kubectl kustomize deploy/k8s | Out-File -Encoding utf8 benchmarks\results\k8s_rendered.yaml
Write-Host "K8s rendered bytes:" (Get-Item benchmarks\results\k8s_rendered.yaml).Length

Remove-Item benchmarks\results\tracepulse.exe, benchmarks\results\loadgen.exe -Force -ErrorAction SilentlyContinue
Write-Host "DONE."
