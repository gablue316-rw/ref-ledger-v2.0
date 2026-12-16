# Run locally. These four values together are a private key. Never log or commit them.
param([string]$Path = (Join-Path $HOME '.ref-ledger/secrets/firebase-service-account.json'))
$ErrorActionPreference = 'Stop'
$raw = [IO.File]::ReadAllText($Path)
try {
    $account = ConvertFrom-Json -InputObject $raw
} catch {
    throw 'The service account file contains invalid JSON.'
}
if ($account.type -ne 'service_account' -or $account.project_id -ne 'ref-ledger' -or
    $account.client_email -ne 'ref-ledger-notifications@ref-ledger.iam.gserviceaccount.com' -or
    $account.private_key -notmatch 'BEGIN PRIVATE KEY') {
    throw 'Expected the Ref Ledger Notifications service account.'
}
$bytes = [Text.Encoding]::UTF8.GetBytes($raw)
$encoded = [Convert]::ToBase64String($bytes).TrimEnd('=').Replace('+','-').Replace('/','_')
$size = [int][Math]::Ceiling($encoded.Length / 4.0)
$lines = for ($i = 0; $i -lt 4; $i++) {
    $offset = $i * $size
    $part = $encoded.Substring($offset, [Math]::Min($size, $encoded.Length - $offset))
    $name = 'FIREBASE_SA_B64_' + ($i + 1)
    if ($name.Length + $part.Length -gt 1023) { throw 'Credential exceeds the four-part limit.' }
    "$name=$part"
}
$block = $lines -join "`r`n"
Set-Clipboard -Value $block
$copy = Get-Clipboard -Raw
if ($copy.TrimEnd() -cne $block) { throw 'Clipboard verification failed.' }
Write-Host 'Four Firebase variables verified. Paste directly into Back4App using Paste .env.'
