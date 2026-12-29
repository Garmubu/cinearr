package desktop

func keepAwake() (release func()) { return whileOpen("/usr/bin/caffeinate", "-i", "/bin/cat") }
