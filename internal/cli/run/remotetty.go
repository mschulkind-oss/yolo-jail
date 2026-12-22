package run

import "github.com/mschulkind-oss/yolo-jail/internal/paths"

// remoteTTYHostVars are the launcher's environment variables that name an ssh or tmux
// session. Any one of them set means the terminal is remote or multiplexed, and the jail
// gets the boolean paths.RemoteTTYEnv instead of their values: SSH_CONNECTION carries host
// addresses, SSH_TTY and TMUX carry device and socket paths, and none of them may enter a
// container.
var remoteTTYHostVars = []string{"SSH_CONNECTION", "SSH_CLIENT", "SSH_TTY", "TMUX"}

// remoteTTYEnvArgs is the `-e YOLO_REMOTE_TTY=1` pair for a launch whose host environment
// names an ssh or tmux session, or nothing when none does.
func (o *Options) remoteTTYEnvArgs() []string {
	for _, name := range remoteTTYHostVars {
		if o.Getenv(name) != "" {
			return []string{"-e", paths.RemoteTTYEnv + "=1"}
		}
	}
	return nil
}
