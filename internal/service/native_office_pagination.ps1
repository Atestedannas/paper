param([Parameter(Mandatory=$true)][string]$RequestPath)
$ErrorActionPreference='Stop'
$request=[IO.File]::ReadAllText((Resolve-Path -LiteralPath $RequestPath).Path) | ConvertFrom-Json
$inputPath=(Resolve-Path -LiteralPath $request.docx).Path
$outputPath=[IO.Path]::GetFullPath($request.pdf)
$recordPath=$outputPath+'.native.json'
if ((Test-Path -LiteralPath $outputPath) -or (Test-Path -LiteralPath $recordPath)) { throw 'Refusing to overwrite native pagination artifacts.' }
function Get-PaginationSHA([string]$Path) {
    $stream=[IO.File]::OpenRead($Path)
    $algorithm=[Security.Cryptography.SHA256]::Create()
    try { return ([BitConverter]::ToString($algorithm.ComputeHash($stream))).Replace('-','').ToLowerInvariant() }
    finally { $algorithm.Dispose(); $stream.Dispose() }
}
$beforeHash=Get-PaginationSHA $inputPath
if ($beforeHash -ne $request.document_sha256) { throw 'Pagination request source has changed.' }
$app=$null; $doc=$null; $owned=$false; $saved=$null
$record=[ordered]@{status='failed';document_sha256=$beforeHash;production_accuracy_claim=$false}
try {
    if (@(Get-Process WINWORD -ErrorAction SilentlyContinue).Count) { throw 'An existing Word session is open; refusing to attach.' }
    $previous=@(Get-Process -Name wps,WINWORD -ErrorAction SilentlyContinue | Select-Object -ExpandProperty Id)
    $app=New-Object -ComObject Word.Application
    $new=@(Get-Process -Name wps,WINWORD -ErrorAction SilentlyContinue | Where-Object {$_.Id -notin $previous} | Select-Object -ExpandProperty Id)
    if (-not $new.Count -or $app.Documents.Count -ne 0) { throw 'No exclusive empty Office automation session.' }
    $owned=$true
    $paths=@($new | ForEach-Object {(Get-Process -Id $_).Path})
    $kind='Microsoft Word'
    if (@($paths | Where-Object {[IO.Path]::GetFileName($_) -ieq 'wps.exe'}).Count) { $kind='WPS Writer' }
    $record.engine=$kind+' '+[string]$app.Build
    $record.engine_process_paths=$paths
    $saved=@{alerts=$app.DisplayAlerts;security=$app.AutomationSecurity;visible=$app.Visible;links=$app.Options.UpdateLinksAtOpen;printfields=$app.Options.UpdateFieldsAtPrint;printlinks=$app.Options.UpdateLinksAtPrint}
    $app.Visible=$false; $app.DisplayAlerts=0; $app.AutomationSecurity=3
    $app.Options.UpdateLinksAtOpen=$false; $app.Options.UpdateFieldsAtPrint=$false; $app.Options.UpdateLinksAtPrint=$false
    $doc=$app.Documents.Open($inputPath,$false,$true,$false)
    if ($null -eq $doc) { throw 'Office returned no document.' }
    $doc.Repaginate()
    $record.page_count=[int]$doc.ComputeStatistics(2)
    $readings=@()
    foreach ($target in $request.targets) {
        if (-not $doc.Bookmarks.Exists([string]$target.anchor)) { throw 'Requested bookmark is missing.' }
        $range=$doc.Bookmarks.Item([string]$target.anchor).Range.Duplicate
        try {
            $range.Collapse(1)
            $section=$doc.Sections.Item([int]$range.Information(2))
            try {
                $readings += [ordered]@{anchor=[string]$target.anchor;physical_page=[int]$range.Information(3);adjusted_number=[int]$range.Information(1);page_height=[double]$section.PageSetup.PageHeight;footer_top=[double]($section.PageSetup.PageHeight-$section.PageSetup.BottomMargin)}
            } finally { [void][Runtime.InteropServices.Marshal]::FinalReleaseComObject($section) }
        } finally { [void][Runtime.InteropServices.Marshal]::FinalReleaseComObject($range) }
    }
    $record.bookmarks=$readings
    # Render these exact read-only bytes. Do not trust an in-memory TOC update
    # or save Office's unrelated XML normalization back into the candidate.
    $doc.ExportAsFixedFormat($outputPath,17,$false)
    if ((Get-PaginationSHA $inputPath) -ne $beforeHash) { throw 'Read-only pagination changed DOCX.' }
    if ([int]$doc.ComputeStatistics(2) -ne $record.page_count) { throw 'Pagination changed during export.' }
    $record.pdf_sha256=Get-PaginationSHA $outputPath
    $record.source_unchanged=$true
    $record.fields_saved_by_office=$false
    $record.status='passed'
} catch { $record.error=$_.Exception.Message; $record.error_line=$_.InvocationInfo.ScriptLineNumber }
finally {
    if ($null -ne $app) {
        if ($saved) { try {$app.DisplayAlerts=$saved.alerts;$app.AutomationSecurity=$saved.security;$app.Visible=$saved.visible;$app.Options.UpdateLinksAtOpen=$saved.links;$app.Options.UpdateFieldsAtPrint=$saved.printfields;$app.Options.UpdateLinksAtPrint=$saved.printlinks} catch {$record.restore_error=$_.Exception.Message} }
        if ($null -ne $doc) { try {$doc.Close(0)} catch {}; [void][Runtime.InteropServices.Marshal]::FinalReleaseComObject($doc) }
        try {if ($owned -and $app.Documents.Count -eq 0) {$app.Quit(0)}} catch {}
        [void][Runtime.InteropServices.Marshal]::FinalReleaseComObject($app)
    }
    [GC]::Collect();[GC]::WaitForPendingFinalizers()
    [IO.File]::WriteAllText($recordPath,($record | ConvertTo-Json -Depth 8))
}
if ($record.status -ne 'passed') { Write-Error $record.error; exit 1 }
