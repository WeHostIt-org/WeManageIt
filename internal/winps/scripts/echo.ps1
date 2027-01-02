# Answers what it gets: the agent's check that PowerShell works here.
if ($a.say) { Write-Host $a.say }
if ($a.fail) { throw $a.fail }
@{ text = [string]$a.text }
