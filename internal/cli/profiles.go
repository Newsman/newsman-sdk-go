package cli

import (
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
)

// defaultProfile is the name of the profile used when none is named and the file names none.
const defaultProfile = "default"

var profileName = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]{0,63}$`)

// Profile is one saved account.
type Profile struct {
	// Name is the name of the profile.
	Name string
	// Token is the authorization token: "<user_id>-<api_key>".
	Token string
	// Endpoint is the API base URL; empty for the usual one.
	Endpoint string
	// ReadOnly: commands that use the profile never change anything.
	ReadOnly bool
}

// ProfileStore is the named accounts ("profiles") the command line tool keeps on this computer,
// in one JSON file only its owner can read. The PHP, Node.js, Python and Ruby tools read and
// write the same file, in the same format.
type ProfileStore struct {
	// Path is the path of the file.
	Path string
}

type storedProfiles struct {
	defaultName string
	profiles    []Profile // in the order of the file
}

// DefaultProfilePath is where the file is for this user: $NEWSMAN_CONFIG, or newsman/config.json
// under the configuration directory of the user (XDG_CONFIG_HOME, HOME/.config, APPDATA). ok is
// false when no home directory is known.
func DefaultProfilePath(env map[string]string) (string, bool) {
	if env["NEWSMAN_CONFIG"] != "" {
		return env["NEWSMAN_CONFIG"], true
	}
	for _, place := range [][2]string{{"XDG_CONFIG_HOME", "newsman"}, {"HOME", ".config/newsman"}, {"APPDATA", "newsman"}} {
		if dir := env[place[0]]; dir != "" {
			return strings.TrimRight(dir, `/\`) + "/" + place[1] + "/config.json", true
		}
	}
	return "", false
}

// IsValidProfileName is true for letters, digits, dots, dashes and underscores, starting with a
// letter or a digit, at most 64 characters.
func IsValidProfileName(name string) bool { return profileName.MatchString(name) }

// All are the saved profiles, in the order of the file. It returns a *ConfigurationError when
// the file cannot be read as JSON.
func (s *ProfileStore) All() ([]Profile, error) {
	data, err := s.read()
	if err != nil {
		return nil, err
	}
	return data.profiles, nil
}

// Get is a saved profile; ok is false when there is none by that name.
func (s *ProfileStore) Get(name string) (Profile, bool, error) {
	data, err := s.read()
	if err != nil {
		return Profile{}, false, err
	}
	for _, p := range data.profiles {
		if p.Name == name {
			return p, true, nil
		}
	}
	return Profile{}, false, nil
}

// DefaultName is the profile used when none is named.
func (s *ProfileStore) DefaultName() (string, error) {
	data, err := s.read()
	if err != nil {
		return "", err
	}
	return data.defaultName, nil
}

// Set saves a profile, in place of the one with the same name. The first profile saved becomes
// the default one.
func (s *ProfileStore) Set(name, token, endpoint string, readOnly, makeDefault bool) error {
	data, err := s.read()
	if err != nil {
		return err
	}
	profile := Profile{Name: name, Token: token, Endpoint: endpoint, ReadOnly: readOnly}
	replaced := false
	for i, p := range data.profiles {
		if p.Name == name {
			data.profiles[i] = profile
			replaced = true
		}
	}
	if !replaced {
		data.profiles = append(data.profiles, profile)
	}
	if makeDefault || len(data.profiles) == 1 {
		data.defaultName = name
	}
	return s.write(data)
}

// Remove removes a profile; false when there was no such profile.
func (s *ProfileStore) Remove(name string) (bool, error) {
	data, err := s.read()
	if err != nil {
		return false, err
	}
	index := -1
	for i, p := range data.profiles {
		if p.Name == name {
			index = i
		}
	}
	if index < 0 {
		return false, nil
	}
	data.profiles = append(data.profiles[:index], data.profiles[index+1:]...)
	if data.defaultName == name {
		data.defaultName = defaultProfile
		if len(data.profiles) > 0 {
			data.defaultName = data.profiles[0].Name
		}
	}
	return true, s.write(data)
}

func (s *ProfileStore) read() (storedProfiles, error) {
	data := storedProfiles{defaultName: defaultProfile}
	raw, err := os.ReadFile(s.Path)
	if errors.Is(err, fs.ErrNotExist) {
		return data, nil
	}
	var decoded any
	if err == nil {
		decoded, err = parseJSON(raw)
	}
	stored, isObject := decoded.(object)
	if _, isList := decoded.([]any); err != nil || (!isObject && !isList) {
		return data, &ConfigurationError{Message: fmt.Sprintf("The configuration file %s cannot be read as JSON.", s.Path)}
	}

	var entries object
	switch profiles, _ := stored.get("profiles"); p := profiles.(type) {
	case object:
		entries = p
	case []any:
		// PHP writes a list for what it holds under whole-number names.
		for i, v := range p {
			entries = append(entries, member{strconv.Itoa(i), v})
		}
	}
	for _, entry := range entries {
		profile, _ := entry.Value.(object)
		token, _ := profile.get("token")
		text, ok := token.(string)
		if !ok || text == "" {
			continue
		}
		endpoint, _ := profile.get("endpoint")
		endpointText, _ := endpoint.(string)
		readOnly, _ := profile.get("read_only")
		data.profiles = append(data.profiles, Profile{Name: entry.Key, Token: text, Endpoint: endpointText, ReadOnly: readOnly == true})
	}
	if name, _ := stored.get("default_profile"); name != nil {
		if text, ok := name.(string); ok && text != "" {
			data.defaultName = text
		}
	}
	return data, nil
}

func (s *ProfileStore) write(data storedProfiles) error {
	dir := filepath.Dir(s.Path)
	if err := makePrivateDirectories(dir); err != nil {
		return &ConfigurationError{Message: fmt.Sprintf("The directory %s cannot be created.", dir)}
	}

	profiles := object{}
	for _, p := range data.profiles {
		profiles = append(profiles, member{p.Name, obj("token", p.Token, "endpoint", p.Endpoint, "read_only", p.ReadOnly)})
	}
	text := encode(obj("default_profile", data.defaultName, "profiles", profiles), false) + "\n"

	// Written under another name with the final permissions, then moved: the keys are never in
	// a file other users can read, and a failed write leaves the old file whole.
	random := make([]byte, 6)
	_, _ = rand.Read(random)
	temporary := s.Path + "." + hex.EncodeToString(random) + ".tmp"
	fail := func() error {
		_ = os.Remove(temporary)
		return &ConfigurationError{Message: fmt.Sprintf("The configuration file %s cannot be written.", s.Path)}
	}
	file, err := os.OpenFile(temporary, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		return fail()
	}
	_, werr := file.WriteString(text)
	cerr := file.Close()
	if werr != nil || cerr != nil || os.Chmod(temporary, 0o600) != nil || os.Rename(temporary, s.Path) != nil {
		return fail()
	}
	return nil
}

// makePrivateDirectories creates a directory and the missing ones above it, each open to its
// owner only.
func makePrivateDirectories(dir string) error {
	var missing []string
	for current := dir; ; {
		if info, err := os.Stat(current); err == nil && info.IsDir() {
			break
		}
		missing = append(missing, current)
		parent := filepath.Dir(current)
		if parent == current || parent == "" {
			break
		}
		current = parent
	}
	for i := len(missing) - 1; i >= 0; i-- {
		if err := os.Mkdir(missing[i], 0o700); err != nil {
			// Made by another run of the tool in the meantime.
			if info, statErr := os.Stat(missing[i]); statErr != nil || !info.IsDir() {
				return err
			}
		}
	}
	return nil
}
