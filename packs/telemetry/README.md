# telemetry

Cgroup-bound self-profiling telemetry for a jail (`yolo-telemetry`), backed by the host `hurld`
collector (`hurld/v1` NDJSON metrics and bounded `hurld-deep-probe/v1` stack profiles).

The host daemon derives the jail's cgroup identity strictly from the host-side container
inspection (`--launch-input`) and never trusts any cgroup path or container name supplied by
the jail.

## Usage

On the host:
```sh
yolo pack add telemetry
```

In the workspace:
```sh
yolo request telemetry self
```

Then apply on the host (`yolo config apply`) and restart the jail. Inside the jail:
```sh
yolo-telemetry metrics --tail 10
yolo-telemetry probe --duration-ms 3000 --freq 499 --top 15
```
