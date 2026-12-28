# Host health

Host health shows what is going wrong on a Server before it stops working: failing disks, degraded arrays, heat, failed services, a clock that drifts, pending updates and certificates that expire. The Server's agent reads it and sends it as metrics to [Observe](OBSERVABILITY.md).

Where to find it:

- **Infrastructure → Hosts**, and the **Host** tab of a Server's page: the **Host Health** panel of one Server.
- **Observe → Ingestion → Host Health** (administrators): every Server with its problems and kernel. **View** opens one.
- The **Host Health** dashboard template: disks, temperatures, CPU speed, swapping, network errors and updates over time, for one Server or all.
- **Explore**: every metric below, by name.

Everyone who may read a Server sees its health. Host health comes with Observe, so it is in the full app and in the Observe edition.

## What you see

**Problems** lists what is wrong in the latest readings, worst first. The other tabs show the readings: **Storage**, **CPU and Memory**, **Network and Sensors**, **Services and Updates** and **Processes**. A value the Server did not report reads *Unknown*, never zero.

Readings older than ten minutes are not shown. When there are none, the agent is offline, older than this feature, or its metrics collection is off.

A kernel is **behind** when another Server you may read has the same operating system and version and runs a newer kernel.

## Collectors

**Collectors** on the Host Health panel sets what the agent of one Server reads. Each line says what is read, what the Server needs for it, and how it is doing. Changes need write access to the Server and are recorded in the audit log.

Collectors only read. They never change anything on the Server, and one runs at a time.

| Collector | Reads | Needs | Default |
|---|---|---|---|
| Disk Health | SMART health, wear, temperature and error counts, with `smartctl`. Sleeping disks are not woken | smartmontools, and the agent as the system service with `-host-root` | On, every 30 minutes |
| Arrays and Pools | Software RAID, ZFS pools and datasets, Btrfs devices, the Unraid array | `-host-root` for ZFS and Unraid | On, every 5 minutes |
| Mounts | Filesystems mounted read-only, and entries of `/etc/fstab` that are not mounted | `-host-root` for `/etc/fstab` | On, every 5 minutes |
| CPU Speed and Throttling | Speed of each CPU, and how often heat slowed them down | | On, every minute |
| Temperatures, Fans and Power | The sensors in `/sys/class/hwmon` | | On, every minute |
| Memory Pressure | Swapping, and processes stopped because memory ran out | | On, every minute |
| Network Links | State and speed of each interface, and the connection tracking table | | On, every minute |
| Services | Failed systemd units and service restarts | systemd, and `-host-root` | On, every minute |
| Time Sync | Whether the clock is synchronized, and how far it is off | Linux | On, every minute |
| Updates and Restarts | Pending updates, security updates, and whether a restart is needed | `-host-root` | On, every hour |
| Top Processes | Names of the processes that use the most CPU, memory and disk, with their container. At most 20 names at a time and 200 a day, the rest as *other*; long numbers in a name show as # | | Off |
| Certificate Files | Name and expiry date of the certificates in the folders you list | `-host-root` and folders | Off |
| Server Hardware Sensors | The management controller's sensors, with `ipmitool` | ipmitool and `-host-root` | Off |
| NVIDIA GPUs | Use, memory, temperature and power, with `nvidia-smi` | The NVIDIA driver and `-host-root` | Off |

A collector says **Working**, **Nothing to read** (such as sensors in a virtual machine), **Program not installed**, **No access** or **Failed**. See [Agent setup](AGENT-SETUP.md#host-management) for `-host-root`.

Basic use of CPU, memory, disks and network comes from the agent's normal metrics (`node_*`), which the panel shows beside these.

### Interval and CPU limit

- **Every (Seconds)** changes how often a collector reads. Empty uses its default. Each has a shortest interval, so an expensive one cannot run all the time.
- **CPU Limit** is what all collectors together may use, as a percent of one CPU (5 by default, at most 50). Over it, the next reading waits longer.
- Between two readings the agent sends the last values again every minute, so charts and alerts do not lose them.

### Certificate folders

Certificate Files looks only in the folders listed, at most 20. Only administrators add folders, and folders that hold secrets are refused, such as `/root` and `/etc/ssl/private`. Private keys in the same files are skipped and never sent.

### What is never sent

- Command lines, arguments, environment variables and user names of processes.
- Serial numbers of disks.
- Private keys, and any other content of certificate files.

## Alerts

**Add Alert Rules** adds ready-made rules, to the **Host Health** group unless named otherwise, under [Alert Rules](OBSERVABILITY.md#alerting):

- Disk Failing, Disk Worn Out
- Array Degraded, Filesystem Read-Only
- Thermal Throttling, Out of Memory
- Clock Not Synchronized, Service Failed
- Restart Needed (after a day), Certificate File Expiring (14 days)
- CPU Busy, Memory Almost Full, Disk Space Almost Full (90%)
- Container Keeps Restarting, Container Near Its Memory Limit, in the group **Containers**
- Backup Failed, Backup Late (two days), in the group **Backup Policies**

[Starter kits](STARTER-KITS.md) add the ones that fit a kind of server. They cover the Servers that the person who adds them may read. After that they are ordinary rules: change the thresholds, silence them or delete them. A rule that exists is not added twice.

Failed and recovered services are also sent as log lines with the label `source="systemd-units"`, so they show on a timeline in Explore and can be used in log alerts.

## Metrics

All names start with `wmi_host_`. Besides the labels below, each series has `wmi_environment` (the Server's ID) and `host` (its host name). Series that belong to a tenant's containers have the tenant's owner label and no `host`.

The last column is the most series a collector sends for one Server. More are left out and counted in `wmi_host_collector_dropped_series`.

| Collector | Metrics (labels) | Series |
|---|---|---|
| Disk Health | `disk_info` (device, model, protocol); `disk_healthy`, `disk_temperature_celsius`, `disk_power_on_hours`, `disk_wear_percent`, `disk_spare_percent`, `disk_reallocated_sectors`, `disk_pending_sectors`, `disk_media_errors_total` (device) | 400 |
| Arrays and Pools | `array_state` (array, kind, state); `array_healthy`, `array_devices`, `array_devices_missing`, `array_errors_total`, `array_sync_percent`, `array_started` (array, kind); `array_disk_healthy`, `array_disk_errors_total`, `array_disk_temperature_celsius` (array, disk, role); `pool_size_bytes`, `pool_used_bytes` (pool, kind); `dataset_used_bytes`, `dataset_available_bytes` (dataset) | 500 |
| Mounts | `mount_read_only`, `mount_missing` (mountpoint, fstype) | 200 |
| CPU Speed and Throttling | `cpu_frequency_hertz` (cpu); `cpu_thermal_throttles_total` | 260 |
| Temperatures, Fans and Power | `temperature_celsius`, `temperature_limit_celsius`, `fan_rpm`, `power_watts` (chip, sensor) | 300 |
| Memory Pressure | `oom_kills_total`, `swap_in_bytes_total`, `swap_out_bytes_total` | 10 |
| Network Links | `network_up`, `network_speed_bits_per_second` (device); `conntrack_entries`, `conntrack_limit` | 140 |
| Services | `units` (state); `unit_failed`, `unit_restarts_total` (unit) | 260 |
| Time Sync | `time_synchronized`, `time_offset_seconds`, `time_max_error_seconds` | 5 |
| Updates and Restarts | `updates_pending`, `security_updates_pending`, `reboot_required`, `package_lists_age_seconds` | 10 |
| Top Processes | `process_cpu_percent`, `process_memory_bytes`, `process_io_bytes_per_second`, `process_count` (process, container) | 200 |
| Certificate Files | `certificate_expiry_timestamp_seconds` (path, name) | 100 |
| Server Hardware Sensors | `temperature_celsius`, `fan_rpm`, `power_watts` (chip, sensor); `hardware_sensor_ok` (sensor) | 200 |
| NVIDIA GPUs | `gpu_utilization_percent`, `gpu_memory_used_bytes`, `gpu_memory_total_bytes`, `gpu_temperature_celsius`, `gpu_power_watts` (gpu, name) | 80 |
| Every collector | `collector_state` (collector, state), `collector_cpu_seconds`, `collector_duration_seconds`, `collector_dropped_series` (collector) | 4 each |

Average CPU, memory and disk use over time are in the older names `wmi_host_cpu_percent`, `wmi_host_memory_*` and `wmi_host_disk_used_bytes`, `wmi_host_disk_total_bytes` and `wmi_host_disk_percent`, which come from [Monitoring](MONITORING.md).

## Notes

- **Time Sync** asks the kernel. With chrony, the kernel only knows the clock is synchronized when `rtcsync` is in `chrony.conf`, which most distributions set.
- **Updates and Restarts** uses the package lists already on the Server and never refreshes them. **Package Lists** says how old they are.
- An agent in a container without the host's files can only run the collectors that need nothing.

## API

| Request | Who | What |
|---|---|---|
| `GET /api/observe/host-health` | Everyone, for the Servers they may read | Problems and kernel of each Server |
| `GET /api/observe/host-health/{environmentId}` | The same | One Server's readings |
| `GET /api/observe/host-collectors` | The same | The collectors, and each Server's settings |
| `PUT /api/observe/host-collectors/{environmentId}` | Write access to the Server | Changes them; needs the current `version` |
| `GET /api/observe/rules/host-starters` | Everyone | The ready-made rules |
| `POST /api/observe/rules/host-starters` | Operators and administrators | Adds the chosen ones |
