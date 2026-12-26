package configmap_test

import (
	"testing"

	"github.com/valcryst/birdy-ng/internal/configmap"
)

const internalKernelBody = `  persist; # keep routes on exit
  scan time 10;
  merge paths on limit 8;
  ipv4 {
    table t_edge; # policy table
    export all;
  };
  debug { states };`

func TestParseInternalFieldsReadsKernelOptionsAndChannel(t *testing.T) {
	fields, err := configmap.ParseInternalFields("kernel", internalKernelBody)
	if err != nil {
		t.Fatal(err)
	}
	for key, want := range map[string]string{"persist": "on", "scan time": "10", "merge paths": "on limit 8", "metric": ""} {
		if got := fields.Option(key).Value; got != want {
			t.Errorf("%s = %q, want %q", key, got, want)
		}
	}
	channel, ok := fields.Channel("ipv4")
	if !ok {
		t.Fatal("the ipv4 channel is missing")
	}
	values, err := configmap.ParsePipeFields(channel.Body)
	if err != nil || values.Table != "t_edge" || values.Export.Kind != configmap.PipeFilterAll {
		t.Errorf("channel = %+v, %v", values, err)
	}
	if len(fields.Other) != 1 || fields.Other[0] != "debug { states }" {
		t.Errorf("other = %q", fields.Other)
	}
}

func TestApplyInternalFieldsChangesOnlyNamedStatements(t *testing.T) {
	channel := func(body string, fields configmap.PipeFields, replacements map[string]string) *configmap.InternalChannel {
		t.Helper()
		next, err := configmap.ApplyChannelFields(body, fields, replacements)
		if err != nil {
			t.Fatal(err)
		}
		return &configmap.InternalChannel{Family: "ipv4", Body: next}
	}
	kernel, err := configmap.ParseInternalFields("kernel", internalKernelBody)
	if err != nil {
		t.Fatal(err)
	}
	old, _ := kernel.Channel("ipv4")
	for _, c := range []struct {
		name, protocol, body string
		edit                 configmap.InternalEdit
		want                 string
	}{
		{"kernel options and channel", "kernel", internalKernelBody, configmap.InternalEdit{
			Options: map[string]string{"scan time": "scan time 20;", "merge paths": "", "metric": "metric 50;"},
			Channels: map[string]*configmap.InternalChannel{"ipv4": channel(old.Body,
				configmap.PipeFields{Table: "t_edge", Export: configmap.PipeFilter{Kind: configmap.PipeFilterAll}},
				map[string]string{"import": "import none;"})},
		}, `  persist; # keep routes on exit
  scan time 20;
  ipv4 {
    table t_edge; # policy table
    export all;
    import none;
  };
  debug { states };
  metric 50;`},
		{"bare channel gets a body", "kernel", "  ipv4;", configmap.InternalEdit{
			Channels: map[string]*configmap.InternalChannel{"ipv4": channel("", configmap.PipeFields{}, map[string]string{"export": "export all;"})},
		}, "  ipv4 {\n    export all;\n  };"},
		{"channel on one line", "kernel", "  ipv4 { export none; };", configmap.InternalEdit{
			Channels: map[string]*configmap.InternalChannel{"ipv4": channel(" export none; ", configmap.PipeFields{}, map[string]string{"export": "export all;"})},
		}, "  ipv4 { export all; };"},
		{"direct channels and patterns", "direct", "  ipv4;\n  ipv6;\n  interface \"lo\";", configmap.InternalEdit{
			Channels:      map[string]*configmap.InternalChannel{"ipv6": nil},
			SetInterfaces: true, Interfaces: []string{`interface "lo", "eth*";`},
		}, "  ipv4;\n  interface \"lo\", \"eth*\";"},
		{"device interface removed", "device", "  scan time 10;\n  interface \"eth0\" { preferred 192.0.2.1; };", configmap.InternalEdit{
			SetInterfaces: true,
		}, "  scan time 10;"},
	} {
		t.Run(c.name, func(t *testing.T) {
			got, err := configmap.ApplyInternalFields(c.protocol, c.body, c.edit)
			if err != nil || got != c.want {
				t.Errorf("body = %v\n%s\nwant\n%s", err, got, c.want)
			}
		})
	}
}

func TestInternalFieldsKeepWhatTheFormCannotShow(t *testing.T) {
	const body = "  scan /* s */ time 10;\n  interface \"eth0\" { preferred EDGE_IP; };\n  interface \"eth1\" { /* later */ preferred 192.0.2.1; };"
	fields, err := configmap.ParseInternalFields("device", body)
	if err != nil {
		t.Fatal(err)
	}
	if fields.Option("scan time").Written == "" || fields.InterfacesWritten == "" || fields.Interfaces != nil {
		t.Errorf("fields = %+v, want the commented statements kept as written", fields)
	}
	if _, err := configmap.ApplyInternalFields("device", body, configmap.InternalEdit{Options: map[string]string{"scan time": ""}}); err == nil {
		t.Error("a statement with a comment inside was replaced")
	}
	if _, err := configmap.ParseInternalFields("kernel", "ipv4;\nipv4;"); err == nil {
		t.Error("a repeated channel has no single value to show")
	}
}

func TestApplyDraftWritesInternalProtocols(t *testing.T) {
	const config = "protocol device {}\nprotocol kernel {\n  ipv4 { export all; };\n}\n"
	parsed, _ := parseConfigFiles(t, birdConf(config))
	block := configmap.InternalBlocks(parsed, "kernel")[0]
	change := func(kind configmap.ChangeKind, body string) configmap.Draft {
		return configmap.Draft{Internal: []configmap.InternalDraft{{Protocol: "kernel", PipeDraft: configmap.PipeDraft{
			Kind: kind, File: block.File, FileHash: block.FileHash, Offset: block.Offset, Body: body,
		}}}}
	}
	for _, c := range []struct {
		name  string
		draft configmap.Draft
		want  string
	}{
		{"update", change(configmap.ChangeUpdate, "  persist;\n  ipv4 { export all; };"),
			"protocol device {}\nprotocol kernel {\n  persist;\n  ipv4 { export all; };\n}\n"},
		{"delete", change(configmap.ChangeDelete, ""), "protocol device {}\n"},
		{"create", configmap.Draft{Internal: []configmap.InternalDraft{{Protocol: "direct", PipeDraft: configmap.PipeDraft{
			Kind: configmap.ChangeCreate, Name: "lan", Body: "  ipv4;",
		}}}}, config + "\nprotocol direct lan {\n  ipv4;\n}\n"},
	} {
		t.Run(c.name, func(t *testing.T) {
			parsed, root := parseConfigFiles(t, birdConf(config))
			draft := c.draft
			if at := &draft.Internal[0]; at.File != "" {
				at.File = configmap.InternalBlocks(parsed, "kernel")[0].File
			}
			if got := applyDraft(t, parsed, root, draft)["bird.conf"]; got != c.want {
				t.Errorf("config =\n%s\nwant\n%s", got, c.want)
			}
		})
	}
	wrong := change(configmap.ChangeUpdate, "  persist;")
	wrong.Internal[0].Protocol = "direct"
	assertRefused(t, parsed, wrong, "the config no longer matches the block at this file and offset")
}
