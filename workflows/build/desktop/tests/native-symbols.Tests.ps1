$ErrorActionPreference = 'Stop'
$script = Join-Path $PSScriptRoot '../assets/scripts/build-windows.ps1'
$tokens = $null
$errors = $null
$ast = [System.Management.Automation.Language.Parser]::ParseFile($script, [ref]$tokens, [ref]$errors)
if ($errors.Count) { throw $errors }
$function = $ast.Find({ param($node)
    $node -is [System.Management.Automation.Language.FunctionDefinitionAst] -and $node.Name -eq 'Assert-PublicDesktopRuntime'
}, $true)
. ([scriptblock]::Create($function.Extent.Text))
$directory = Join-Path ([System.IO.Path]::GetTempPath()) ('dockpipe-stage-' + [Guid]::NewGuid().ToString('N'))
New-Item -ItemType Directory -Path (Join-Path $directory 'nested') | Out-Null
try {
    [System.IO.File]::WriteAllText((Join-Path $directory 'dockpipe-launcher.exe'), 'release executable')
    Assert-PublicDesktopRuntime -RuntimeDirectory $directory
    foreach ($extension in @('.PDB', '.obj', '.ilk', '.exp', '.lib', '.pch', '.iobj', '.ipdb', '.idb')) {
        $privateFile = Join-Path $directory "nested/private$extension"
        [System.IO.File]::WriteAllText($privateFile, 'private build file')
        $rejected = $false
        try { Assert-PublicDesktopRuntime -RuntimeDirectory $directory } catch { $rejected = $true }
        if (-not $rejected) { throw "Private extension accepted: $extension" }
        Remove-Item -LiteralPath $privateFile
    }
    Write-Host 'Public Windows native stage boundary passed'
} finally {
    Remove-Item -LiteralPath $directory -Recurse -Force
}

$ninjaLookup = $ast.Find({ param($node)
    $node -is [System.Management.Automation.Language.AssignmentStatementAst] -and
        $node.Left -is [System.Management.Automation.Language.VariableExpressionAst] -and
        $node.Left.VariablePath.UserPath -eq 'ninja'
}, $true)
if (-not $ninjaLookup) { throw 'Windows desktop Ninja lookup was not found' }

$directory = Join-Path ([System.IO.Path]::GetTempPath()) ('dockpipe-ninja-' + [Guid]::NewGuid().ToString('N'))
$firstDirectory = Join-Path $directory 'first tools'
$secondDirectory = Join-Path $directory 'second tools'
$originalPath = $env:PATH
try {
    $fixturePaths = foreach ($toolsDirectory in @($firstDirectory, $secondDirectory)) {
        New-Item -ItemType Directory -Path $toolsDirectory | Out-Null
        $executable = Join-Path $toolsDirectory 'ninja.exe'
        [System.IO.File]::WriteAllText($executable, '')
        if (-not $IsWindows) {
            chmod +x $executable
            if ($LASTEXITCODE -ne 0) { throw "Could not create the Ninja fixture: $executable" }
        }
        $executable
    }
    $env:PATH = @($firstDirectory, $secondDirectory) -join [System.IO.Path]::PathSeparator
    . ([scriptblock]::Create($ninjaLookup.Extent.Text))
    if (@($ninja).Count -ne 1 -or $ninja.Source -ne $fixturePaths[0]) {
        throw 'Windows desktop Ninja lookup must select exactly the first executable on PATH'
    }
    Write-Host 'Windows desktop Ninja PATH precedence passed'
} finally {
    $env:PATH = $originalPath
    Remove-Item -LiteralPath $directory -Recurse -Force
}
