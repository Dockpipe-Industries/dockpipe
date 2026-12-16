//go:build windows

package remotecmd

const windowsTaskInventoryScript = `
function Read-DockpipeTaskResults($task) {
    # Ten minutes covers two occurrences at the ordinary logon retry cadence.
    # Task history is optional. A missing log never turns one failure into a loop.
    $filter = "*[System[(EventID=201) and TimeCreated[timediff(@SystemTime) <= 600000]] and EventData[Data[@Name='TaskName']='$($task.Path)']]"
    $events = Get-WinEvent -LogName 'Microsoft-Windows-TaskScheduler/Operational' -FilterXPath $filter -MaxEvents 2 -ErrorAction SilentlyContinue
    foreach ($event in $events) {
        $eventXML = [xml]$event.ToXml()
        foreach ($field in $eventXML.Event.EventData.Data) {
            $code = [uint32]0
            if ($field.Name -ceq 'ResultCode' -and [uint32]::TryParse($field.InnerText, [ref]$code)) {
                $code
            }
        }
    }
}

function Read-DockpipeTasks($folder) {
    $count = 0
    # Dockpipe registers these tasks in the root scheduler folder. Include hidden
    # registrations. Bound result size and history lookups in one inventory call.
    foreach ($task in $folder.GetTasks(1)) {
        if ([string]$task.Name -cnotmatch '^com\.dockpipe\.remote\.(broker|worker)\.[0-9a-f]{12}$') {
            continue
        }
        if (++$count -gt 128) {
            @{error = 'Dockpipe Task Scheduler inventory reached its 128-registration limit.'}
            break
        }
        try {
            $xml = Read-TaskXML $task
            $state = [int]$task.State
            $disabled = -not $task.Enabled
            $result = [uint32]([long]$task.LastTaskResult -band 4294967295L)
            $recent = @()
            if (-not $disabled -and $state -in 2,3 -and $result -ne 0) {
                try {
                    $recent = @(Read-DockpipeTaskResults $task)
                } catch {
                    # Task history is independent of the last run result.
                }
            }
            @{
                name = [string]$task.Name
                xml = $xml
                state = $state
                disabled = $disabled
                last_result = $result
                recent_results = $recent
            }
        } catch {
            @{error = "Could not inspect scheduled task $($task.Name)."}
        }
    }
}
`
