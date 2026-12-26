package paths

import "path/filepath"

// The live host broker doorway's paths (docs/design/zero-restart-live-operation.md). Every one is
// under GlobalStorage and never under its cache/, which jails mount read-write.

// JailLiveBrokersDir is where a jail reads the endpoint files of host brokers activated after it
// started. It is a read-only bind of LiveBrokersDir, so nothing in the jail can forge or replace
// one. Launch-time endpoints stay in JailHostServicesDir.
const JailLiveBrokersDir = "/run/yolo-live-brokers"

// LiveBrokersDir is the host side of JailLiveBrokersDir for one jail. Only its keeper writes it.
func LiveBrokersDir(cname string) string {
	return filepath.Join(GlobalStorage(), "live-brokers", JailShortHash(cname))
}

// KeeperControlDir holds every keeper's control socket and staging directory. No jail mounts it.
func KeeperControlDir() string { return filepath.Join(GlobalStorage(), "keeper-control") }

// KeeperControlSocket is the control socket of one jail's keeper.
func KeeperControlSocket(cname string) string {
	return filepath.Join(KeeperControlDir(), JailShortHash(cname)+".sock")
}

// LiveBrokerStagingDir is where one activation's front publishes before the keeper commits it. The
// base name is the jail's host-services name, because a broker takes its jail identity from the
// base name of its publication directory (svcendpoint.PublicationJailID).
func LiveBrokerStagingDir(cname, requestID string) string {
	hash := JailShortHash(cname)
	return filepath.Join(KeeperControlDir(), "staging-"+hash, requestID, HostServicesDirName(hash))
}
