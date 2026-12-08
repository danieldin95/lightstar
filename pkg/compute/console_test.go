package compute

import "testing"

func TestConsoleLogFile(t *testing.T) {
	guest := &DomainXML{}
	data := `<domain type='kvm'><devices>
    <serial type='pty'>
      <log file='/lightstar/datastore/01/app/console.log' append='on'/>
      <target port='0'/>
    </serial>
  </devices></domain>`
	if err := guest.Decode(data); err != nil {
		t.Fatal(err)
	}
	if path := guest.ConsoleLogFile(); path != "/lightstar/datastore/01/app/console.log" {
		t.Fatalf("ConsoleLogFile = %q", path)
	}

	for name, xmlData := range map[string]string{
		"no serial":  `<domain><devices></devices></domain>`,
		"no log":     `<domain><devices><serial type='pty'><target port='0'/></serial></devices></domain>`,
		"empty path": `<domain><devices><serial type='pty'><log file=' '/></serial></devices></domain>`,
	} {
		plain := &DomainXML{}
		if err := plain.Decode(xmlData); err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		if path := plain.ConsoleLogFile(); path != "" {
			t.Fatalf("%s: ConsoleLogFile = %q", name, path)
		}
	}
}
