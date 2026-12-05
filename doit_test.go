/*
Copyright 2018 The Doctl Authors All rights reserved.
Licensed under the Apache License, Version 2.0 (the "License");
you may not use this file except in compliance with the License.
You may obtain a copy of the License at
    http://www.apache.org/licenses/LICENSE-2.0
Unless required by applicable law or agreed to in writing, software
distributed under the License is distributed on an "AS IS" BASIS,
WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
See the License for the specific language governing permissions and
limitations under the License.
*/

package doctl

import (
	"os"
	"reflect"
	"regexp"
	"testing"

	"github.com/digitalocean/godo"
	"github.com/spf13/pflag"
	"github.com/spf13/viper"
)

func TestMain(m *testing.M) {
	os.Exit(m.Run())
}

func TestUserAgent(t *testing.T) {
	pattern := `doctl\/([0-9]+\.?){3}(-dev)? \(([\w ]+){2}\)`
	re := regexp.MustCompile(pattern)

	t.Run("release version", func(t *testing.T) {
		dv := DoitVersion
		DoitVersion = Version{Major: 0, Minor: 1, Patch: 2}

		ua := userAgent()
		if !re.MatchString(ua) {
			t.Errorf("expected %s to match %s", ua, pattern)
		}
		DoitVersion = dv
	})

	t.Run("dev version", func(t *testing.T) {
		ua := userAgent()
		if !re.MatchString(ua) {
			t.Errorf("expected %s to match %s", ua, pattern)
		}
	})
}

func TestVersion(t *testing.T) {
	slr1 := &stubLatestRelease{version: "0.1.0"}
	slr2 := &stubLatestRelease{version: "1.0.0"}

	cases := []struct {
		v    Version
		s    string
		json string
		ver  string
		slr  LatestVersioner
	}{
		// version with no label
		{
			v: Version{Major: 0, Minor: 1, Patch: 2},
			s: `doctl version 0.1.2
API endpoint: https://api.digitalocean.com/`,
			json: "{\n  \"version\": \"0.1.2\",\n  \"apiEndpoint\": \"https://api.digitalocean.com/\",\n  \"latestRelease\": \"0.1.0\"\n}",
			ver:  "0.1.2",
			slr:  slr1,
		},
		// version with label
		{
			v: Version{Major: 0, Minor: 1, Patch: 2, Label: "dev"},
			s: `doctl version 0.1.2-dev
API endpoint: https://api.digitalocean.com/`,
			json: "{\n  \"version\": \"0.1.2-dev\",\n  \"apiEndpoint\": \"https://api.digitalocean.com/\",\n  \"latestRelease\": \"0.1.0\"\n}",
			ver:  "0.1.2-dev",
			slr:  slr1,
		},
		// version with label and build
		{
			v:    Version{Major: 0, Minor: 1, Patch: 2, Label: "dev", Build: "12345"},
			s:    "doctl version 0.1.2-dev\nGit commit hash: 12345\nAPI endpoint: https://api.digitalocean.com/",
			json: "{\n  \"version\": \"0.1.2-dev\",\n  \"commit\": \"12345\",\n  \"apiEndpoint\": \"https://api.digitalocean.com/\",\n  \"latestRelease\": \"0.1.0\"\n}",
			ver:  "0.1.2-dev",
			slr:  slr1,
		},
		// version with no label and higher released version
		{
			v:    Version{Major: 0, Minor: 1, Patch: 2},
			s:    "doctl version 0.1.2\nAPI endpoint: https://api.digitalocean.com/\nrelease 1.0.0 is available, check it out! ",
			json: "{\n  \"version\": \"0.1.2\",\n  \"apiEndpoint\": \"https://api.digitalocean.com/\",\n  \"latestRelease\": \"1.0.0\",\n  \"notification\": \"release 1.0.0 is available, check it out!\"\n}",
			ver:  `0.1.2`,
			slr:  slr2,
		},
		// version with dev label and released version
		{
			v:    Version{Major: 1, Minor: 0, Patch: 0, Label: "dev"},
			s:    "doctl version 1.0.0-dev\nAPI endpoint: https://api.digitalocean.com/\nrelease 1.0.0 is available, check it out! ",
			json: "{\n  \"version\": \"1.0.0-dev\",\n  \"apiEndpoint\": \"https://api.digitalocean.com/\",\n  \"latestRelease\": \"1.0.0\",\n  \"notification\": \"release 1.0.0 is available, check it out!\"\n}",
			ver:  `1.0.0-dev`,
			slr:  slr2,
		},
		// version with release label and released version available
		{
			v:    Version{Major: 1, Minor: 0, Patch: 0, Label: "release"},
			s:    "doctl version 1.0.0-release\nAPI endpoint: https://api.digitalocean.com/",
			json: "{\n  \"version\": \"1.0.0-release\",\n  \"apiEndpoint\": \"https://api.digitalocean.com/\",\n  \"latestRelease\": \"1.0.0\"\n}",
			ver:  `1.0.0-release`,
			slr:  slr2,
		},
	}

	for _, c := range cases {
		if got, want := c.v.String(), c.ver; got != want {
			t.Errorf("version string for %#v = %q; want = %q", c.v, got, want)
		}
		if got, want := c.v.Complete(c.slr), c.s; got != want {
			t.Errorf("complete version string for %#v = %q; want = %q", c.v, got, want)
		}
		if got, want := c.v.CompleteJSON(c.slr), c.json; got != want {
			t.Errorf("complete version json for %#v = %q; want = %q", c.v, got, want)
		}
	}
}

type stubLatestRelease struct {
	version string
}

func (slr stubLatestRelease) LatestVersion() (string, error) {
	return slr.version, nil
}

// TestGetGodoClientBaseURL pins the precedence that lets a caller-supplied
// base URL act as a default while --api-url (DIGITALOCEAN_API_URL) still wins.
func TestGetGodoClientBaseURL(t *testing.T) {
	const customDefault = "https://agents.example.test/"
	cases := []struct {
		name   string
		apiURL string
		opts   []godo.ClientOpt
		want   string
	}{
		{
			name: "no options and no api-url leaves godo's default",
			want: "https://api.digitalocean.com/",
		},
		{
			name: "caller-supplied base URL applies",
			opts: []godo.ClientOpt{godo.SetBaseURL(customDefault)},
			want: customDefault,
		},
		{
			name:   "api-url wins over a caller-supplied base URL",
			apiURL: "https://ohr-agent.do-ai-test.run/",
			opts:   []godo.ClientOpt{godo.SetBaseURL(customDefault)},
			want:   "https://ohr-agent.do-ai-test.run/",
		},
		{
			name:   "api-url applies with no caller options",
			apiURL: "https://example.test/",
			want:   "https://example.test/",
		},
		// Older doctl versions wrote every flag default into config.yaml, so this
		// value is usually left over rather than chosen. It must not undo a host
		// that --region selected (MARSOHS-2805).
		{
			name:   "an api-url equal to the default does not replace a caller-supplied base URL",
			apiURL: "https://api.digitalocean.com/",
			opts:   []godo.ClientOpt{godo.SetBaseURL(customDefault)},
			want:   customDefault,
		},
		{
			name:   "the default api-url without a trailing slash is still the default",
			apiURL: "https://api.digitalocean.com",
			opts:   []godo.ClientOpt{godo.SetBaseURL(customDefault)},
			want:   customDefault,
		},
		{
			name:   "the default api-url in other letter case is still the default",
			apiURL: "HTTPS://API.DigitalOcean.com/",
			opts:   []godo.ClientOpt{godo.SetBaseURL(customDefault)},
			want:   customDefault,
		},
		{
			name:   "a default api-url with no caller options leaves godo's default",
			apiURL: "https://api.digitalocean.com/",
			want:   "https://api.digitalocean.com/",
		},
	}

	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			viper.Set("api-url", c.apiURL)
			t.Cleanup(func() { viper.Set("api-url", "") })

			client, err := (&LiveConfig{}).GetGodoClient(false, false, "fake-token", c.opts...)
			if err != nil {
				t.Fatalf("GetGodoClient() unexpected error: %v", err)
			}
			if got := client.BaseURL.String(); got != c.want {
				t.Errorf("BaseURL = %q; want %q", got, c.want)
			}
		})
	}
}

func TestExplicitAPIURL(t *testing.T) {
	cases := []struct {
		name   string
		apiURL string
		want   string
	}{
		{"unset", "", ""},
		{"blank", "   ", ""},
		{"the default", "https://api.digitalocean.com/", ""},
		{"the default without a trailing slash", "https://api.digitalocean.com", ""},
		{"the default with surrounding space", " https://api.digitalocean.com/ ", ""},
		{"another host", "https://api.preview.example.com/", "https://api.preview.example.com/"},
		{"a regional host", "https://api-mem1.digitalocean.com/", "https://api-mem1.digitalocean.com/"},
		{"the default host on another scheme", "http://api.digitalocean.com/", "http://api.digitalocean.com/"},
		{"the default host with a path", "https://api.digitalocean.com/proxy/", "https://api.digitalocean.com/proxy/"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			viper.Set("api-url", c.apiURL)
			t.Cleanup(func() { viper.Set("api-url", "") })
			if got := ExplicitAPIURL(); got != c.want {
				t.Errorf("ExplicitAPIURL() = %q; want %q", got, c.want)
			}
		})
	}
}

func TestResolvedAPIURL(t *testing.T) {
	t.Run("default", func(t *testing.T) {
		viper.Set("api-url", "")
		t.Cleanup(func() { viper.Set("api-url", "") })
		if got, want := ResolvedAPIURL(), DefaultAPIURL; got != want {
			t.Errorf("ResolvedAPIURL() = %q; want %q", got, want)
		}
	})

	t.Run("override", func(t *testing.T) {
		const custom = "https://ohr-agent.do-ai-test.run/"
		viper.Set("api-url", custom)
		t.Cleanup(func() { viper.Set("api-url", "") })
		if got, want := ResolvedAPIURL(), custom; got != want {
			t.Errorf("ResolvedAPIURL() = %q; want %q", got, want)
		}
	})
}

func TestCommandName(t *testing.T) {
	t.Run("snap name set to goland", func(t *testing.T) {
		const snapName = "goland"

		t.Setenv("SNAP_NAME", snapName)

		// When run under `go test`, os.Args[0] will be different every time,
		// so only check that the Snap name is not "goland".
		if actual := CommandName(); actual == snapName {
			t.Errorf("expected name not to equal %s, got %s", snapName, actual)
		}
	})

	t.Run("snap name set to doctl", func(t *testing.T) {
		const expected = "doctl"

		t.Setenv("SNAP_NAME", expected)

		if actual := CommandName(); actual != expected {
			t.Errorf("got %s, want %s", actual, expected)
		}
	})
}

func TestIsDefaultAPIURL(t *testing.T) {
	for in, want := range map[string]bool{
		"https://api.digitalocean.com":      true,
		"https://api.digitalocean.com/":     true,
		" HTTPS://API.DigitalOcean.com/ ":   true,
		"https://api-mem1.digitalocean.com": false,
		"http://api.digitalocean.com":       false,
		"https://api.digitalocean.com/v2":   false,
		"":                                  false,
	} {
		if got := IsDefaultAPIURL(in); got != want {
			t.Errorf("IsDefaultAPIURL(%q) = %v, want %v", in, got, want)
		}
	}
}

func TestLiveConfigGetStringMapStringFromFlag(t *testing.T) {
	flags := pflag.NewFlagSet("put", pflag.ContinueOnError)
	flags.StringToStringP("data", "", map[string]string{}, "")
	viper.BindPFlag("secret.put.data", flags.Lookup("data"))
	t.Cleanup(viper.Reset)

	if err := flags.Parse([]string{"--data", "user=loader", "--data", "password=a=b"}); err != nil {
		t.Fatal(err)
	}

	got, err := (&LiveConfig{}).GetStringMapString("secret.put", "data")
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 2 || got["user"] != "loader" || got["password"] != "a=b" {
		t.Errorf("got %v, want map[password:a=b user:loader]", got)
	}
}

func TestLiveConfigGetStringMapStringFromStringArrayFlag(t *testing.T) {
	cases := []struct {
		name    string
		args    []string
		want    map[string]string
		wantErr bool
	}{
		{
			name: "two properties",
			args: []string{"--data", "user=loader", "--data", "password=hunter2"},
			want: map[string]string{"user": "loader", "password": "hunter2"},
		},
		{
			name: "comma in value",
			args: []string{"--data", "password=a,b"},
			want: map[string]string{"password": "a,b"},
		},
		{
			name: "comma-separated pairs in one flag stay one property",
			args: []string{"--data", "user=loader,password=hunter2"},
			want: map[string]string{"user": "loader,password=hunter2"},
		},
		{
			name: "quotes in value",
			args: []string{"--data", `inner=a"b`, "--data", `wrapped="ab"`, "--data", `trailing=abc"`},
			want: map[string]string{"inner": `a"b`, "wrapped": `"ab"`, "trailing": `abc"`},
		},
		{
			name: "trailing bracket on last value",
			args: []string{"--data", "user=loader", "--data", "password=abc]"},
			want: map[string]string{"user": "loader", "password": "abc]"},
		},
		{
			name: "leading bracket on first key",
			args: []string{"--data", "[key=v", "--data", "user=loader"},
			want: map[string]string{"[key": "v", "user": "loader"},
		},
		{
			name: "value of only brackets",
			args: []string{"--data", "open=[", "--data", "wrapped=[abc]", "--data", "close=]]"},
			want: map[string]string{"open": "[", "wrapped": "[abc]", "close": "]]"},
		},
		{
			name: "equals signs in value",
			args: []string{"--data", "password=a=b=="},
			want: map[string]string{"password": "a=b=="},
		},
		{
			name: "surrounding whitespace and newline kept",
			args: []string{"--data", "pad= a b ", "--data", "multi=line1\nline2"},
			want: map[string]string{"pad": " a b ", "multi": "line1\nline2"},
		},
		{
			name: "empty value",
			args: []string{"--data", "password="},
			want: map[string]string{"password": ""},
		},
		{
			name: "repeated key keeps the last value",
			args: []string{"--data", "password=first", "--data", "password=second"},
			want: map[string]string{"password": "second"},
		},
		{
			name:    "missing equals sign",
			args:    []string{"--data", "password"},
			wantErr: true,
		},
	}

	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			flags := pflag.NewFlagSet("put", pflag.ContinueOnError)
			flags.StringArrayP("data", "", []string{}, "")
			viper.BindPFlag("secret.put.data", flags.Lookup("data"))
			t.Cleanup(viper.Reset)

			if err := flags.Parse(c.args); err != nil {
				t.Fatal(err)
			}

			got, err := (&LiveConfig{}).GetStringMapString("secret.put", "data")
			if c.wantErr {
				if err == nil {
					t.Fatalf("expected an error, got %v", got)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			if !reflect.DeepEqual(got, c.want) {
				t.Errorf("got %q, want %q", got, c.want)
			}
		})
	}
}
