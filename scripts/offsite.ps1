# Run with a protected working directory and one-shot credentials from a secrets provider.
param(
    [Parameter(Mandatory)][ValidateSet('backup','restore')][string]$Mode,
    [Parameter(Mandatory)][string]$StagingDirectory,
    [string]$RecoveryDatabase,
    [string]$PgBin = 'C:\Program Files\PostgreSQL\18\bin'
)
$ErrorActionPreference='Stop'
if (!$env:SS_BACKUP_URL -or !$env:SS_BACKUP_KEY) { throw 'Missing backup credentials' }
if (!$env:PGDATABASE -or !$env:PGHOST -or !$env:PGUSER) { throw 'Set explicit PGDATABASE, PGHOST and PGUSER' }
$folder = (Resolve-Path -LiteralPath $StagingDirectory).Path
$name = "registry-$([guid]::NewGuid().ToString('N')).dump"
$path = Join-Path $folder $name
$tool = Join-Path $PSScriptRoot '..\bin\ssbackup.exe'
try {
    if ($Mode -eq 'backup') {
        & "$PgBin\pg_dump.exe" --no-password -Fc -f $path
        if ($LASTEXITCODE) { throw 'Dump failed' }
        $digest = & $tool push $path
        if ($LASTEXITCODE) { throw 'Off-site upload failed' }
        Write-Output $digest
    } else {
        if (!$env:SS_BACKUP_DIGEST -or $RecoveryDatabase -notmatch '^recovery_[a-z0-9_]{1,45}$' -or $RecoveryDatabase -eq $env:PGDATABASE) {
            throw 'Supply the trusted digest and a fresh recovery_ database name'
        }
        & $tool pull $path
        if ($LASTEXITCODE) { throw 'Authenticated restore download failed' }
        & "$PgBin\createdb.exe" --no-password $RecoveryDatabase
        if ($LASTEXITCODE) { throw 'Recovery requires a new database' }
        & "$PgBin\pg_restore.exe" --no-password --exit-on-error --single-transaction -d $RecoveryDatabase $path
        if ($LASTEXITCODE) { throw 'Restore failed. Keep the recovery database offline' }
        Write-Output 'Restore completed. Validate permissions, data and telemetry before cutover.'
    }
} finally {
    if (Test-Path -LiteralPath $path -PathType Leaf) { Remove-Item -LiteralPath $path -Force }
}
