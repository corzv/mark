# Installs local speech-to-text (whisper.cpp + model) and text-to-speech (edge-tts)
# for Mark into ~/.mark/tools. Safe to re-run: skips what is already there.
param(
    [string]$WhisperRelease = "b5907",
    [string]$WhisperAsset = "whisper-bin-win-cuda-12.4.0-x64.zip",  # use whisper-bin-x64.zip for CPU only
    [string]$Model = "ggml-large-v3-turbo-q5_0.bin"
)
$ErrorActionPreference = "Stop"
$tools = Join-Path $HOME ".mark\tools"
$whisperDir = Join-Path $tools "whisper"
New-Item -ItemType Directory -Force $whisperDir | Out-Null

$cli = Get-ChildItem $whisperDir -Recurse -Filter whisper-cli.exe -ErrorAction SilentlyContinue | Select-Object -First 1
if (-not $cli) {
    $zip = Join-Path $tools $WhisperAsset
    $url = "https://github.com/ggml-org/whisper.cpp/releases/download/$WhisperRelease/$WhisperAsset"
    Write-Host "Downloading $url"
    Invoke-WebRequest $url -OutFile $zip
    Expand-Archive $zip -DestinationPath $whisperDir -Force
    Remove-Item $zip
    $cli = Get-ChildItem $whisperDir -Recurse -Filter whisper-cli.exe | Select-Object -First 1
}
Write-Host "whisper-cli: $($cli.FullName)"

$modelPath = Join-Path $whisperDir $Model
if (-not (Test-Path $modelPath)) {
    $url = "https://huggingface.co/ggerganov/whisper.cpp/resolve/main/$Model"
    Write-Host "Downloading $url"
    Invoke-WebRequest $url -OutFile "$modelPath.part"
    Move-Item "$modelPath.part" $modelPath
}
Write-Host "model: $modelPath"

Write-Host "Installing edge-tts (Python)"
python -m pip install --quiet --upgrade edge-tts
Write-Host "Done. Add to ~/.mark/config.yaml:"
Write-Host "voice:"
Write-Host "  whisper_cli: $($cli.FullName -replace '\\','/')"
Write-Host "  whisper_model: $($modelPath -replace '\\','/')"
