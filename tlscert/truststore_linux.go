// Copyright 2018 The mkcert Authors. All rights reserved.
// Use of this source code is governed by a BSD-style
// license that can be found in third_party/mkcert.LICENSE.

package tlscert

import (
	"bytes"
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

const nssBrowsers = "Firefox and/or Chrome/Chromium"

func firefoxProfiles() []string {
	return []string{os.Getenv("HOME") + "/.mozilla/firefox/*",
		os.Getenv("HOME") + "/snap/firefox/common/.mozilla/firefox/*"}
}

// linuxStore is what mkcert detects at start-up about the distribution's trust store.
type linuxStore struct {
	filename     string
	command      []string
	certutilHelp string
}

// detectLinux is mkcert's start-up detection, run on each use.
func detectLinux() (linuxFound linuxStore) {
	{
		switch {
		case binaryExists("apt"):
			linuxFound.certutilHelp = "apt install libnss3-tools"
		case binaryExists("yum"):
			linuxFound.certutilHelp = "yum install nss-tools"
		case binaryExists("zypper"):
			linuxFound.certutilHelp = "zypper install mozilla-nss-tools"
		}
		if pathExists("/etc/pki/ca-trust/source/anchors/") {
			linuxFound.filename = "/etc/pki/ca-trust/source/anchors/%s.pem"
			linuxFound.command = []string{"update-ca-trust", "extract"}
		} else if pathExists("/usr/local/share/ca-certificates/") {
			linuxFound.filename = "/usr/local/share/ca-certificates/%s.crt"
			linuxFound.command = []string{"update-ca-certificates"}
		} else if pathExists("/etc/ca-certificates/trust-source/anchors/") {
			linuxFound.filename = "/etc/ca-certificates/trust-source/anchors/%s.crt"
			linuxFound.command = []string{"trust", "extract-compat"}
		} else if pathExists("/usr/share/pki/trust/anchors") {
			linuxFound.filename = "/usr/share/pki/trust/anchors/%s.pem"
			linuxFound.command = []string{"update-ca-certificates"}
		}
	}
	return linuxFound
}

func certutilInstallHelp() string { return detectLinux().certutilHelp }

func (ca *CA) systemTrustFilename() string {
	return fmt.Sprintf(detectLinux().filename, strings.ReplaceAll(ca.UniqueName(), " ", "_"))
}

func (ca *CA) installPlatform() (bool, error) {
	store := detectLinux()
	if store.command == nil {
		ca.logf("Installing to the system store is not yet supported on this Linux 😣 but %s will still work.", nssBrowsers)
		ca.logf("You can also manually install the root certificate at %q.", filepath.Join(ca.Root, RootName))
		return false, nil
	}

	cert, err := os.ReadFile(filepath.Join(ca.Root, RootName))
	if err != nil {
		return false, wrap(err, "failed to read root certificate")
	}

	cmd := ca.commandWithSudo("tee", ca.systemTrustFilename())
	cmd.Stdin = bytes.NewReader(cert)
	out, err := cmd.CombinedOutput()
	if err != nil {
		return false, cmdErr(err, "tee", out)
	}

	cmd = ca.commandWithSudo(store.command...)
	out, err = cmd.CombinedOutput()
	if err != nil {
		return false, cmdErr(err, strings.Join(store.command, " "), out)
	}

	return true, nil
}

func (ca *CA) uninstallPlatform() (bool, error) {
	store := detectLinux()
	if store.command == nil {
		return false, nil
	}

	cmd := ca.commandWithSudo("rm", "-f", ca.systemTrustFilename())
	out, err := cmd.CombinedOutput()
	if err != nil {
		return false, cmdErr(err, "rm", out)
	}

	// We used to install under non-unique filenames.
	legacyFilename := fmt.Sprintf(store.filename, "mkcert-rootCA")
	if pathExists(legacyFilename) {
		cmd := ca.commandWithSudo("rm", "-f", legacyFilename)
		out, err := cmd.CombinedOutput()
		if err != nil {
			return false, cmdErr(err, "rm (legacy filename)", out)
		}
	}

	cmd = ca.commandWithSudo(store.command...)
	out, err = cmd.CombinedOutput()
	if err != nil {
		return false, cmdErr(err, strings.Join(store.command, " "), out)
	}

	return true, nil
}
