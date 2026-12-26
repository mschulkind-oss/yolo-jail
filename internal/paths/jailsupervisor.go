package paths

// JailDaemonAdditionsEnv carries the ELIGIBLE ADDITIONS (coined in
// docs/design/attach-daemon-activation.md §3): the jail daemons a fresh launch may run but did not
// start, because no selected agent needed them. It is a JSON list in YOLO_JAIL_DAEMONS' entry
// format with four more facts per entry (internal/supervisor's Addition), frozen on the
// container's argv like that payload. The in-jail supervisor starts none of them at boot and,
// asked over its control socket (JailSupervisorDir), starts only what this list names.
const JailDaemonAdditionsEnv = "YOLO_JAIL_DAEMON_ADDITIONS"

// JailSupervisorDir holds the in-jail supervisor's control socket and its single-writer lock, on
// the container's own /run tmpfs: no host mount reaches it, and it dies with the jail.
const JailSupervisorDir = "/run/yolo/supervisor"
