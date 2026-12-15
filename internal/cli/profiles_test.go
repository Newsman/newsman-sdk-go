package cli

import (
	"encoding/json"
	"os"
	"path/filepath"
	"regexp"
	"testing"
	"time"

	"github.com/Newsman/newsman-sdk-go"
	"github.com/Newsman/newsman-sdk-go/newsmantest"
)

// login, logout, profiles, the profile file, and doctor.

// profilePath is where the profile file of a test is: never in the real home folder.
func profilePath(t *testing.T) string {
	t.Helper()
	return filepath.Join(t.TempDir(), "home", "config.json")
}

func configEnv(path string) map[string]string { return map[string]string{"NEWSMAN_CONFIG": path} }

func listsAPI() *newsmantest.MockAPI {
	return newsmantest.New().Always(func(newsmantest.RecordedRequest) any {
		return []any{map[string]any{"list_id": 5}, map[string]any{"list_id": 6}}
	})
}

func stored(t *testing.T, path string) any {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var v any
	if err := json.Unmarshal(data, &v); err != nil {
		t.Fatal(err)
	}
	return v
}

func exists(path string) bool {
	_, err := os.Stat(path)
	return err == nil
}

// -- newsman login --

func TestLoginChecksTheTokenAndSavesTheDefaultProfile(t *testing.T) {
	path := profilePath(t)
	api := listsAPI()
	run := runCLI(t, []string{"login", "--token=" + testToken}, withEnv(configEnv(path)), withAPI(api))

	equal(t, run.code, 0)
	equal(t, run.out, `NewsMAN accepted the token (2 lists). Profile "default" saved in `+path+".\n")
	equal(t, last(t, api).Operation, "list.all")
	sameJSON(t, stored(t, path), map[string]any{
		"default_profile": "default",
		"profiles":        map[string]any{"default": map[string]any{"token": testToken, "endpoint": "", "read_only": false}},
	})
}

func TestLoginSavesANamedProfileWithAnEndpointAndReadOnly(t *testing.T) {
	path := profilePath(t)
	api := listsAPI()
	runCLI(t, []string{"login", "--token=" + testToken}, withEnv(configEnv(path)), withAPI(api))
	run := runCLI(t, []string{"login", "--profile=shop", "--token=7-second", "--endpoint=https://eu.example.org/v2/", "--read-only", "--json"},
		withEnv(configEnv(path)), withAPI(api))

	sameJSON(t, decoded(t, run.out), map[string]any{"profile": "shop", "path": path, "lists": 2, "read_only": true})
	equal(t, last(t, api).URL, "https://eu.example.org/v2/list/all")
	equal(t, field(t, stored(t, path), "default_profile"), any("default"))
	sameJSON(t, field(t, stored(t, path), "profiles", "shop"), map[string]any{
		"token": "7-second", "endpoint": "https://eu.example.org/v2/", "read_only": true,
	})
}

func TestLoginMakesAProfileTheDefaultOneWithMakeDefault(t *testing.T) {
	path := profilePath(t)
	api := listsAPI()
	runCLI(t, []string{"login", "--token=" + testToken}, withEnv(configEnv(path)), withAPI(api))
	runCLI(t, []string{"login", "--profile=shop", "--token=7-second", "--make-default"}, withEnv(configEnv(path)), withAPI(api))

	name, err := (&ProfileStore{Path: path}).DefaultName()
	equal(t, err, nil)
	equal(t, name, "shop")
}

func TestLoginKeepsTheFilePrivate(t *testing.T) {
	path := profilePath(t)
	runCLI(t, []string{"login", "--token=" + testToken}, withEnv(configEnv(path)), withAPI(listsAPI()))

	file, _ := os.Stat(path)
	dir, _ := os.Stat(filepath.Dir(path))
	equal(t, file.Mode().Perm(), os.FileMode(0o600))
	equal(t, dir.Mode().Perm(), os.FileMode(0o700))
}

func TestLoginKeepsEveryFolderItMakesPrivateAndLeavesNoOtherFile(t *testing.T) {
	root := t.TempDir()
	path := filepath.Join(root, "a", "b", "config.json")
	runCLI(t, []string{"login", "--token=" + testToken}, withEnv(configEnv(path)), withAPI(listsAPI()))

	for _, dir := range []string{filepath.Join(root, "a"), filepath.Join(root, "a", "b")} {
		info, _ := os.Stat(dir)
		equal(t, info.Mode().Perm(), os.FileMode(0o700))
	}
	entries, _ := os.ReadDir(filepath.Join(root, "a", "b"))
	equal(t, len(entries), 1)
	equal(t, entries[0].Name(), "config.json")
}

func TestLoginWritesTheFileAsTheOtherToolsDo(t *testing.T) {
	path := profilePath(t)
	runCLI(t, []string{"login", "--token=7-second", "--read-only"}, withEnv(configEnv(path)), withAPI(listsAPI()))

	data, _ := os.ReadFile(path)
	equal(t, string(data), "{\n"+
		"    \"default_profile\": \"default\",\n"+
		"    \"profiles\": {\n"+
		"        \"default\": {\n"+
		"            \"token\": \"7-second\",\n"+
		"            \"endpoint\": \"\",\n"+
		"            \"read_only\": true\n"+
		"        }\n"+
		"    }\n"+
		"}\n")
}

func TestLoginReadsTheTokenFromTheStandardInputWhenItIsPiped(t *testing.T) {
	path := profilePath(t)
	run := runCLI(t, []string{"login"}, withEnv(configEnv(path)), withAPI(listsAPI()), withStdin(testToken+"\n"))

	equal(t, run.code, 0)
	equal(t, run.err, "")
	profile, found, _ := (&ProfileStore{Path: path}).Get("default")
	equal(t, found, true)
	equal(t, profile.Token, testToken)
}

func TestLoginAsksAPersonForTheToken(t *testing.T) {
	run := runCLI(t, []string{"login"}, withEnv(configEnv(profilePath(t))), withAPI(listsAPI()), withStdin(testToken+"\n"), interactive())

	equal(t, run.code, 0)
	contains(t, run.err, "NewsMAN token (user id, a dash, the API key): ")
	notContains(t, run.out+run.err, testToken)
}

func TestLoginTakesTheTokenTypedWhereTheTerminalHidesTheTyping(t *testing.T) {
	path := profilePath(t)
	run := runCLI(t, []string{"login"}, withEnv(configEnv(path)), withAPI(listsAPI()), interactive(), withSecret(testToken))

	equal(t, run.code, 0)
	notContains(t, run.out+run.err, testToken)
	equal(t, field(t, stored(t, path), "profiles", "default", "token"), any(testToken))
}

func TestLoginSavesNothingWhenNewsmanRefusesTheToken(t *testing.T) {
	path := profilePath(t)
	api := newsmantest.New().ReplyError(403, "Invalid API Key")
	run := runCLI(t, []string{"login", "--token=" + testToken}, withEnv(configEnv(path)), withAPI(api))

	equal(t, run.code, 3)
	equal(t, exists(path), false)
}

func TestLoginTriesAgainWhenTheFirstCheckOfTheTokenCannotConnect(t *testing.T) {
	path := profilePath(t)
	api := newsmantest.New().FailWith(&newsman.TransportError{Message: "down", ConnectionFailed: true}).
		Always(func(newsmantest.RecordedRequest) any { return []any{map[string]any{"list_id": 5}} })
	run := runCLI(t, []string{"login", "--token=" + testToken}, withEnv(configEnv(path)), withAPI(api))

	equal(t, run.code, 0)
	equal(t, len(api.Requests()), 2)
	equal(t, field(t, stored(t, path), "profiles", "default", "token"), any(testToken))
}

func TestLoginUsageErrors(t *testing.T) {
	cases := map[string]struct {
		argv    []string
		message string
	}{
		"an invalid profile name": {[]string{"login", "--profile=../x", "--token=" + testToken}, "A profile name has letters"},
		"no token and no input":   {[]string{"login"}, "No token was given."},
	}
	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			path := profilePath(t)
			run := runCLI(t, c.argv, withEnv(configEnv(path)))

			equal(t, run.code, 2)
			contains(t, run.err, c.message)
			equal(t, exists(path), false)
		})
	}
}

// -- saved profiles --

// savedProfiles is the environment of a computer with two profiles: "default" and the read-only
// "shop".
func savedProfiles(t *testing.T) (map[string]string, string) {
	t.Helper()
	path := profilePath(t)
	api := listsAPI()
	runCLI(t, []string{"login", "--token=" + testToken}, withEnv(configEnv(path)), withAPI(api))
	runCLI(t, []string{"login", "--profile=shop", "--token=7-second", "--endpoint=https://eu.example.org/v2/", "--read-only"},
		withEnv(configEnv(path)), withAPI(api))
	return configEnv(path), path
}

func TestSavedProfilesArePrintedAsATableWithoutTheTokens(t *testing.T) {
	env, path := savedProfiles(t)
	run := runCLI(t, []string{"profiles"}, withEnv(env))

	equal(t, run.code, 0)
	equal(t, run.out, "   NAME     USER ID  MODE            ENDPOINT\n"+
		"*  default  12345    read and write  https://api.newsman.app/v2/\n"+
		"   shop     7        read-only       https://eu.example.org/v2/\n")
	contains(t, run.err, "Saved in "+path+". * is the default profile.")
	notContains(t, run.out+run.err, "abcdef")
}

func TestSavedProfilesAreListedAsJSONWithoutTheTokens(t *testing.T) {
	env, path := savedProfiles(t)
	run := runCLI(t, []string{"profiles", "--json"}, withEnv(env))

	sameJSON(t, decoded(t, run.out), map[string]any{
		"path": path,
		"profiles": []any{
			map[string]any{"name": "default", "default": true, "user_id": "12345", "read_only": false, "endpoint": "https://api.newsman.app/v2/"},
			map[string]any{"name": "shop", "default": false, "user_id": "7", "read_only": true, "endpoint": "https://eu.example.org/v2/"},
		},
	})
	notContains(t, run.out, "second")
}

func TestTheDefaultProfileIsUsedWhenThereIsNoTokenInTheEnvironment(t *testing.T) {
	env, _ := savedProfiles(t)
	api := listsAPI()
	runCLI(t, []string{"api", "list.all"}, withEnv(env), withAPI(api))

	equal(t, last(t, api).Header.Get("Authorization"), "Bearer "+testToken)
}

func TestProfileBeatsTheTokenInTheEnvironmentAndUsesTheEndpointOfTheProfile(t *testing.T) {
	env, _ := savedProfiles(t)
	env["NEWSMAN_API_TOKEN"] = "9-fromenv"
	api := listsAPI()
	runCLI(t, []string{"api", "list.all", "--profile=shop"}, withEnv(env), withAPI(api))

	equal(t, last(t, api).Header.Get("Authorization"), "Bearer 7-second")
	equal(t, last(t, api).URL, "https://eu.example.org/v2/list/all")
}

func TestNewsmanProfileNamesTheProfileToUse(t *testing.T) {
	env, _ := savedProfiles(t)
	env["NEWSMAN_PROFILE"] = "shop"
	api := listsAPI()
	runCLI(t, []string{"api", "list.all"}, withEnv(env), withAPI(api))

	equal(t, last(t, api).Header.Get("Authorization"), "Bearer 7-second")
}

func TestAReadOnlyProfileRefusesAWriteCommand(t *testing.T) {
	env, _ := savedProfiles(t)
	run := runCLI(t, []string{"subscribe", "5", "a@newsman.dev", "--profile=shop"}, withEnv(env))

	equal(t, run.code, 7)
	nothingSent(t, run.api)
}

func TestAnUnknownProfileIsAnAuthenticationError(t *testing.T) {
	env, _ := savedProfiles(t)
	run := runCLI(t, []string{"api", "list.all", "--profile=nope"}, withEnv(env))

	equal(t, run.code, 3)
	contains(t, run.err, `There is no profile "nope". Run "newsman profiles", or "newsman login --profile=nope".`)
}

func TestLogoutRemovesTheDefaultProfileSaysTheKeyStaysValidAndAnotherIsDefault(t *testing.T) {
	env, path := savedProfiles(t)
	run := runCLI(t, []string{"logout"}, withEnv(env))

	equal(t, run.code, 0)
	contains(t, run.out, `Profile "default" removed from this computer. The API key is still valid`)
	store := &ProfileStore{Path: path}
	_, found, _ := store.Get("default")
	equal(t, found, false)
	name, _ := store.DefaultName()
	equal(t, name, "shop")
}

func TestLogoutOfAProfileThatIsGoneIsAUsageError(t *testing.T) {
	env, _ := savedProfiles(t)
	run := runCLI(t, []string{"logout", "--profile=nope"}, withEnv(env))

	equal(t, run.code, 2)
	contains(t, run.err, `There is no profile "nope".`)
}

// -- the profile file --

func TestTheProfileFileIsTheOneTheOtherToolsWriteSamePlaceSameFormat(t *testing.T) {
	place := func(env map[string]string) string {
		path, _ := DefaultProfilePath(env)
		return path
	}
	equal(t, place(map[string]string{"NEWSMAN_CONFIG": "/x/c.json", "HOME": "/home/u"}), "/x/c.json")
	equal(t, place(map[string]string{"XDG_CONFIG_HOME": "/cfg/", "HOME": "/home/u"}), "/cfg/newsman/config.json")
	equal(t, place(map[string]string{"HOME": "/home/u"}), "/home/u/.config/newsman/config.json")
	equal(t, place(map[string]string{"APPDATA": `C:\Users\u\AppData\Roaming`}), `C:\Users\u\AppData\Roaming/newsman/config.json`)
	_, known := DefaultProfilePath(map[string]string{})
	equal(t, known, false)

	// As PHP writes it: json_encode with JSON_PRETTY_PRINT.
	path := profilePath(t)
	os.MkdirAll(filepath.Dir(path), 0o700)
	writeFile(t, path, "{\n    \"default_profile\": \"shop\",\n    \"profiles\": {\n        \"shop\": {\n"+
		"            \"token\": \"7-second\",\n            \"endpoint\": \"\",\n"+
		"            \"read_only\": true\n        },\n        \"broken\": {\n"+
		"            \"endpoint\": \"\"\n        }\n    }\n}\n")
	store := &ProfileStore{Path: path}

	name, _ := store.DefaultName()
	equal(t, name, "shop")
	all, _ := store.All()
	equal(t, len(all), 1)
	equal(t, all[0], Profile{Name: "shop", Token: "7-second", Endpoint: "", ReadOnly: true})
}

func TestTheProfileFileWithoutADefaultProfileUsesTheOneNamedDefault(t *testing.T) {
	profiles := `"profiles": {"shop": {"token": "7-second", "endpoint": "", "read_only": false}}`
	for name, content := range map[string]string{
		"no default profile": "{" + profiles + "}",
		"empty":              `{"default_profile": "", ` + profiles + "}",
	} {
		t.Run(name, func(t *testing.T) {
			path := profilePath(t)
			os.MkdirAll(filepath.Dir(path), 0o700)
			writeFile(t, path, content)

			defaultName, _ := (&ProfileStore{Path: path}).DefaultName()
			equal(t, defaultName, "default")
		})
	}
}

func TestSavingASecondProfileLeavesTheDefaultOneUnlessAsked(t *testing.T) {
	store := &ProfileStore{Path: profilePath(t)}
	store.Set("shop", "7-first", "", false, false)
	store.Set("blog", "8-second", "", false, false)

	name, _ := store.DefaultName()
	equal(t, name, "shop")

	store.Set("blog", "8-second", "", false, true)

	name, _ = store.DefaultName()
	equal(t, name, "blog")
}

func TestTheProfileFileThatIsNotJSONIsAConfigurationError(t *testing.T) {
	path := profilePath(t)
	os.MkdirAll(filepath.Dir(path), 0o700)
	writeFile(t, path, "not json")
	run := runCLI(t, []string{"profiles"}, withEnv(configEnv(path)))

	equal(t, run.code, 3)
	contains(t, run.err, "The configuration file "+path+" cannot be read as JSON.")
}

func TestTheProfileFileNeedsAKnownPlace(t *testing.T) {
	run := runCLI(t, []string{"profiles"}, noEnv)

	equal(t, run.code, 3)
	contains(t, run.err, "Set NEWSMAN_CONFIG to the path of the file.")
}

func TestTheProfileFileIsLookedForUnderTheHomeFolderTheProgramGives(t *testing.T) {
	root := t.TempDir()
	home := filepath.Join(root, "person")
	path := home + "/.config/newsman/config.json"
	saved := runCLI(t, []string{"login", "--token=" + testToken}, noEnv, withAPI(listsAPI()), withHome(home))
	equal(t, saved.code, 0)
	equal(t, field(t, stored(t, path), "profiles", "default", "token"), any(testToken))

	api := listsAPI()
	// In place of the home folder the environment names.
	runCLI(t, []string{"api", "list.all"}, withEnv(map[string]string{"HOME": filepath.Join(root, "other")}), withAPI(api), withHome(home))
	equal(t, last(t, api).Header.Get("Authorization"), "Bearer "+testToken)
}

func TestSaysSoWhenNoProfileIsSaved(t *testing.T) {
	path := profilePath(t)
	run := runCLI(t, []string{"profiles"}, withEnv(configEnv(path)))

	equal(t, run.out, `No profile is saved in `+path+`. Run "newsman login".`+"\n")
}

// -- newsman doctor --

func TestDoctorReportsEveryCheckAsJSONWithoutTheToken(t *testing.T) {
	run := runCLI(t, []string{"doctor", "--json"}, withAPI(listsAPI()))
	report := decoded(t, run.out)

	equal(t, run.code, 0)
	equal(t, field(t, report, "ok"), any(true))
	var names []string
	for _, check := range field(t, report, "checks").([]any) {
		names = append(names, field(t, check, "name").(string))
	}
	sameJSON(t, names, []string{"Go", "SDK", "Token", "Endpoint", "Mode", "NewsMAN"})
	if !regexp.MustCompile(`^\d+\.\d+\S* \(1\.23 or above is needed\)$`).MatchString(field(t, report, "checks", 0, "detail").(string)) {
		t.Fatalf("Go: %v", field(t, report, "checks", 0, "detail"))
	}
	equal(t, field(t, report, "checks", 1, "detail"), any("newsman-sdk-go "+newsman.Version+", 218 API operations"))
	equal(t, field(t, report, "checks", 2, "detail"), any("from the environment (NEWSMAN_API_TOKEN), user id 12345"))
	if !regexp.MustCompile(`^accepted the token: 2 lists, answer in \d+ ms$`).MatchString(field(t, report, "checks", 5, "detail").(string)) {
		t.Fatalf("NewsMAN: %v", field(t, report, "checks", 5, "detail"))
	}
	notContains(t, run.out, "abcdef")
}

func TestDoctorMeasuresTheAnswerWithTheClockItIsGiven(t *testing.T) {
	now := time.Unix(10, 0)
	clock := func() time.Time {
		now = now.Add(250 * time.Millisecond)
		return now
	}
	run := runCLI(t, []string{"doctor"}, withAPI(listsAPI()), withClock(clock))

	contains(t, run.out, "ok    NewsMAN              accepted the token: 2 lists, answer in 250 ms\n")
}

func TestDoctorPrintsTheChecksForPeople(t *testing.T) {
	run := runCLI(t, []string{"doctor", "--read-only"}, withAPI(listsAPI()))

	contains(t, run.out, "ok    Mode                 read-only\n")
	contains(t, run.out, "ok    Endpoint             https://api.newsman.app/v2/\n")
}

func TestDoctorNamesThePlaceAProgramThatEmbedsTheToolGivesForItsToken(t *testing.T) {
	run := runCLI(t, []string{"doctor"}, withAPI(listsAPI()), withEnv(map[string]string{
		"NEWSMAN_API_TOKEN": testToken, "NEWSMAN_TOKEN_SOURCE": "the configuration of the application",
	}))

	contains(t, run.out, "from the configuration of the application, user id 12345")
}

func TestDoctorFailsWhenNewsmanRefusesTheToken(t *testing.T) {
	api := newsmantest.New().ReplyError(403, "Invalid API Key")
	run := runCLI(t, []string{"doctor"}, withAPI(api))

	equal(t, run.code, 3)
	contains(t, run.out, "FAIL  NewsMAN              refused the token: Invalid API Key")
}

func TestDoctorFailsWithTheAPIExitCodeForAnAPIErrorAndTheNetworkOneForAFault(t *testing.T) {
	refused := runCLI(t, []string{"doctor", "--no-retry"}, withAPI(newsmantest.New().ReplyErrorStatus(400, 0, "Something is not right")))
	equal(t, refused.code, 4)
	contains(t, refused.out, "FAIL  NewsMAN")

	down := runCLI(t, []string{"doctor", "--no-retry"}, withAPI(newsmantest.New().ReplyErrorStatus(503, 0, "Out of order")))
	equal(t, down.code, 6)
}

func TestDoctorFailsWithTheNetworkExitCodeWhenNewsmanCannotBeReached(t *testing.T) {
	api := newsmantest.New().FailWith(&newsman.TransportError{Message: "connect ECONNREFUSED", ConnectionFailed: true})
	run := runCLI(t, []string{"doctor", "--no-retry", "--json"}, withAPI(api))

	equal(t, run.code, 6)
	equal(t, field(t, decoded(t, run.out), "ok"), any(false))
}

func TestDoctorFailsWhenThereIsNoTokenAndCallsNothing(t *testing.T) {
	run := runCLI(t, []string{"doctor"}, noEnv)

	equal(t, run.code, 3)
	contains(t, run.out, "FAIL  Token                No NewsMAN token is configured.")
	nothingSent(t, run.api)
}
