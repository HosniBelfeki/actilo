package driver

import "testing"

func TestAliasFor(t *testing.T) {
	cases := map[string]string{
		"Camera":             "microsoft.windows.camera:",
		"the camera app":     "microsoft.windows.camera:",
		"la caméra":          "microsoft.windows.camera:",
		"Calculatrice":       "calculator:",
		"Settings.":          "ms-settings:",
		"file explorer":      "explorer.exe",
		"application photos": "ms-photos:",
	}
	for in, want := range cases {
		got, ok := aliasFor(in)
		if !ok || got != want {
			t.Fatalf("aliasFor(%q) = %q,%v want %q", in, got, ok, want)
		}
	}
	if _, ok := aliasFor("excel"); ok {
		t.Fatal("excel is not a built-in alias")
	}
}

func TestMatchStartApp(t *testing.T) {
	apps := []startApp{
		{Name: "Microsoft Teams", AppID: "MSTeams_8wekyb3d8bbwe!MSTeams"},
		{Name: "Excel", AppID: "Microsoft.Office.EXCEL.EXE.15"},
		{Name: "Visual Studio Code", AppID: "Microsoft.VisualStudioCode"},
		{Name: "Visual Studio Installer", AppID: "vsinstaller"},
		{Name: "WhatsApp", AppID: "5319275A.WhatsAppDesktop_cv1g1gvanyjgm!App"},
	}
	cases := map[string]string{
		"excel":              "Microsoft.Office.EXCEL.EXE.15",
		"Teams":              "MSTeams_8wekyb3d8bbwe!MSTeams",
		"whatsapp":           "5319275A.WhatsAppDesktop_cv1g1gvanyjgm!App",
		"visual studio code": "Microsoft.VisualStudioCode",
	}
	for in, want := range cases {
		got, ok := matchStartApp(apps, in)
		if !ok || got.AppID != want {
			t.Fatalf("matchStartApp(%q) = %+v,%v want %s", in, got, ok, want)
		}
	}
	if _, ok := matchStartApp(apps, "photoshop"); ok {
		t.Fatal("photoshop must not match")
	}
}

func TestLooksLikeURIScheme(t *testing.T) {
	for _, s := range []string{"ms-msdt:/id", "file:///C:/x", "javascript:alert(1)", "search-ms:query=x"} {
		if !looksLikeURIScheme(s) {
			t.Fatalf("%q should look like a scheme", s)
		}
	}
	for _, s := range []string{`C:\Windows\notepad.exe`, "notepad", "Microsoft Teams", "d:"} {
		if looksLikeURIScheme(s) {
			t.Fatalf("%q should not look like a scheme", s)
		}
	}
}
