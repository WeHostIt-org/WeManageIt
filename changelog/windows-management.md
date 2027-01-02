### Features

- Windows 10, 11 and Windows Server 2019, 2022 and 2025 connect with a PowerShell command or an installer (MSI), which set up the agent as a Windows service
- Devices show Windows hardware, drives, programs, services, antivirus, firewall, BitLocker, TPM and until when Microsoft gives security updates, on a page with its parts in a grouped list
- Security policies can ask Windows for an up-to-date antivirus, a firewall on every network and a version that still gets updates
- Windows updates are checked, reviewed, installed and verified after a restart with the same plans and maintenance windows as Linux packages, and a device group can leave the timing to Windows or to WeManageIt
- Windows services, scheduled tasks, processes and event logs are read and changed live on the device's page
- PowerShell and Command Prompt terminals, PowerShell scripts, a file manager for every drive and the computer's own Remote Desktop work through the Windows agent, with no open port
- Backups on Windows read from a shadow copy, so open files are saved too, and the agent fetches restic itself
- Windows Firewall is read on the Firewall pages, and rule sets apply to it with the same preview, confirmation and automatic rollback as on Linux
- Vulnerabilities checks Windows and Edge against Microsoft's security documents and common programs against the National Vulnerability Database, and names the update that fixes each finding
- Compliance and Assessments check Windows computers against a security baseline of 30 settings, each with advice on fixing it
- Windows servers send sign-ins and account changes to Observe as lines that read the same in every language, and Detections has starter rules for guessed passwords, new administrators and a cleared Security log
- Local accounts and groups, server roles, and program updates from winget and Chocolatey are managed on a Windows device's page
- Windows servers show IIS sites and pools, Hyper-V virtual machines, Active Directory and SQL Server, with their everyday actions
- Docker on Windows works through the agent
- Creating a Proxmox guest from a Windows template sets its name, address, disk, console password and the WeManageIt agent
