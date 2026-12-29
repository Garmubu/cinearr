//go:build !windows && !darwin

package desktop

func keepAwake() (release func()) {
	return whileOpen("systemd-inhibit", "--what=sleep:idle", "--who=Cinearr", "--why=A film is played on a television", "cat")
}
