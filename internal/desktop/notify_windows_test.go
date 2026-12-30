package desktop

import (
	"encoding/base64"
	"encoding/xml"
	"os/exec"
	"strings"
	"syscall"
	"testing"
	"time"
	"unsafe"
)

// Windows takes the notification: it is in its list, with its texts as they
// are. What it shows on the screen depends on its settings.
func TestNotify(t *testing.T) {
	t.Logf("identity known: %v", CanNotify())
	if err := Notify(awkwardTitle, "Prêt à regarder", func() {}); err != nil {
		t.Fatal(err)
	}
	if err := Notify("Second", "Prêt à regarder", func() {}); err != nil {
		t.Fatal(err)
	}
	script := `[void][Windows.UI.Notifications.ToastNotificationManager, Windows.UI.Notifications, ContentType = WindowsRuntime]
foreach ($n in [Windows.UI.Notifications.ToastNotificationManager]::History.GetHistory('` + AppID + `')) {
  [Convert]::ToBase64String([Text.Encoding]::UTF8.GetBytes($n.Content.GetXml()))
}`
	var texts []string
	until(t, "the notification in the list of Windows", func() bool {
		out, err := exec.Command("powershell", "-NoProfile", "-Command", script).CombinedOutput()
		if err != nil {
			t.Fatalf("%v: %s", err, out)
		}
		texts = nil
		for _, line := range strings.Fields(string(out)) {
			var n struct {
				Texts []string `xml:"visual>binding>text"`
			}
			b, _ := base64.StdEncoding.DecodeString(line)
			if err := xml.Unmarshal(b, &n); err != nil {
				t.Fatalf("%v: %s", err, b)
			}
			texts = append(texts, strings.Join(n.Texts, "\n"))
		}
		return len(texts) > 0
	})
	if !strings.Contains(strings.Join(texts, "\n\n"), awkwardTitle+"\nPrêt à regarder") {
		t.Errorf("the notifications of Windows: %q", texts)
	}
}

// The click of a notification comes back to us, whatever the thread.
func TestDelegate(t *testing.T) {
	clicked := make(chan struct{}, 1)
	d := newDelegate(&iidActivated, func(*comObject) { clicked <- struct{}{} })
	o := *(**comObject)(unsafe.Pointer(&d))
	for _, iid := range []*guid{&iidUnknown, &iidAgileObject, &iidActivated, &iidFailed} {
		var out *comObject
		hr := o.call(0, uintptr(unsafe.Pointer(iid)), uintptr(unsafe.Pointer(&out)))
		if known := iid != &iidFailed; known != (hr == 0) || known != (out == o) {
			t.Errorf("%x: 0x%x %v", iid.data1, hr, out)
		}
	}
	// a thread that is not one of Go
	thread, _, err := kernel32.NewProc("CreateThread").Call(0, 0, o.methods[3], d, 0, 0)
	if thread == 0 {
		t.Fatal(err)
	}
	defer syscall.CloseHandle(syscall.Handle(thread))
	select {
	case <-clicked:
	case <-time.After(10 * time.Second):
		t.Fatal("the click did not come")
	}
}

// A click shows the page in the window, brought back when it is minimised.
func TestShowPage(t *testing.T) {
	p := newPage(t)
	w := openTest(t, p, dataFolder(t))
	p.next(t)
	h := w.hwnd.Load()
	procShowWindow.Call(h, 6) // SW_MINIMIZE
	until(t, "minimised", func() bool { v, _, _ := procIsIconic.Call(h); return v != 0 })
	ShowPage(p.URL + "/#/movie/27205")
	until(t, "the page of the film", func() bool {
		a := ""
		w.on(func() { a = w.address })
		return a == p.URL+"/#/movie/27205"
	})
	if v, _, _ := procIsIconic.Call(h); v != 0 {
		t.Error("the window is still minimised")
	}
}
