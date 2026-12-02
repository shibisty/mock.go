// Copyright 2018 The mkcert Authors. All rights reserved.
// Use of this source code is governed by a BSD-style
// license that can be found in third_party/mkcert.LICENSE.

package tlscert

import (
	"bytes"
	"encoding/asn1"
	"fmt"
	"os"
	"path/filepath"

	"howett.net/plist"
)

const nssBrowsers = "Firefox"

func firefoxProfiles() []string {
	return []string{os.Getenv("HOME") + "/Library/Application Support/Firefox/Profiles/*"}
}

func certutilInstallHelp() string { return "brew install nss" }

var trustSettings []interface{}
var _, _ = plist.Unmarshal(trustSettingsData, &trustSettings)
var trustSettingsData = []byte(`
<array>
	<dict>
		<key>kSecTrustSettingsPolicy</key>
		<data>
		KoZIhvdjZAED
		</data>
		<key>kSecTrustSettingsPolicyName</key>
		<string>sslServer</string>
		<key>kSecTrustSettingsResult</key>
		<integer>1</integer>
	</dict>
	<dict>
		<key>kSecTrustSettingsPolicy</key>
		<data>
		KoZIhvdjZAEC
		</data>
		<key>kSecTrustSettingsPolicyName</key>
		<string>basicX509</string>
		<key>kSecTrustSettingsResult</key>
		<integer>1</integer>
	</dict>
</array>
`)

func (ca *CA) installPlatform() (bool, error) {
	cmd := ca.commandWithSudo("security", "add-trusted-cert", "-d", "-k", "/Library/Keychains/System.keychain", filepath.Join(ca.Root, RootName))
	out, err := cmd.CombinedOutput()
	if err != nil {
		return false, cmdErr(err, "security add-trusted-cert", out)
	}

	// Make trustSettings explicit, as older Go does not know the defaults.
	// https://github.com/golang/go/issues/24652

	plistFile, err := os.CreateTemp("", "trust-settings")
	if err != nil {
		return false, wrap(err, "failed to create temp file")
	}
	_ = plistFile.Close()
	defer os.Remove(plistFile.Name())

	cmd = ca.commandWithSudo("security", "trust-settings-export", "-d", plistFile.Name())
	out, err = cmd.CombinedOutput()
	if err != nil {
		return false, cmdErr(err, "security trust-settings-export", out)
	}

	plistData, err := os.ReadFile(plistFile.Name())
	if err != nil {
		return false, wrap(err, "failed to read trust settings")
	}
	plistData, err = withTrustSettings(plistData, ca.Cert.Subject.ToRDNSequence())
	if err != nil {
		return false, err
	}
	err = os.WriteFile(plistFile.Name(), plistData, 0o600)
	if err != nil {
		return false, wrap(err, "failed to write trust settings")
	}

	cmd = ca.commandWithSudo("security", "trust-settings-import", "-d", plistFile.Name())
	out, err = cmd.CombinedOutput()
	if err != nil {
		return false, cmdErr(err, "security trust-settings-import", out)
	}

	return true, nil
}

// withTrustSettings sets the trust settings of the CA's entry in exported trust settings.
func withTrustSettings(plistData []byte, subject interface{}) ([]byte, error) {
	var plistRoot map[string]interface{}
	_, err := plist.Unmarshal(plistData, &plistRoot)
	if err != nil {
		return nil, wrap(err, "failed to parse trust settings")
	}

	rootSubjectASN1, _ := asn1.Marshal(subject)

	if v, _ := plistRoot["trustVersion"].(uint64); v != 1 {
		return nil, fmt.Errorf("unsupported trust settings version: %v", plistRoot["trustVersion"])
	}
	trustList, _ := plistRoot["trustList"].(map[string]interface{})
	for key := range trustList {
		entry, _ := trustList[key].(map[string]interface{})
		if _, ok := entry["issuerName"]; !ok {
			continue
		}
		issuerName, _ := entry["issuerName"].([]byte)
		if !bytes.Equal(rootSubjectASN1, issuerName) {
			continue
		}
		entry["trustSettings"] = trustSettings
		break
	}

	plistData, err = plist.MarshalIndent(plistRoot, plist.XMLFormat, "\t")
	return plistData, wrap(err, "failed to serialize trust settings")
}

func (ca *CA) uninstallPlatform() (bool, error) {
	cmd := ca.commandWithSudo("security", "remove-trusted-cert", "-d", filepath.Join(ca.Root, RootName))
	out, err := cmd.CombinedOutput()
	if err != nil {
		return false, cmdErr(err, "security remove-trusted-cert", out)
	}

	return true, nil
}
