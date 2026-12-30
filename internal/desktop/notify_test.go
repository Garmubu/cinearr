package desktop

import (
	"encoding/xml"
	"testing"
)

// awkwardTitle holds what a title may that XML does not.
const awkwardTitle = `Amélie & « l’été » <b>"7"</b> 'Ça' 東京 {x} ]]>`

func TestNotificationXML(t *testing.T) {
	content := notificationXML(awkwardTitle, "Prêt à regarder")
	var got struct {
		Texts []string `xml:"visual>binding>text"`
	}
	if err := xml.Unmarshal([]byte(content), &got); err != nil {
		t.Fatalf("%v: %s", err, content)
	}
	if len(got.Texts) != 2 || got.Texts[0] != awkwardTitle || got.Texts[1] != "Prêt à regarder" {
		t.Fatalf("%q", got.Texts)
	}
}
