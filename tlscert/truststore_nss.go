// Copyright 2018 The mkcert Authors. All rights reserved.
// Use of this source code is governed by a BSD-style
// license that can be found in third_party/mkcert.LICENSE.

package tlscert

import (
	"bytes"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
)

// nssState is what mkcert detects at start-up about NSS (Firefox, Chrome on Linux); here it
// is detected on each use, so a long-running program sees browsers installed later.
type nssState struct {
	hasNSS       bool
	hasCertutil  bool
	certutilPath string
}

func nssDBs() []string {
	return []string{
		filepath.Join(os.Getenv("HOME"), ".pki/nssdb"),
		filepath.Join(os.Getenv("HOME"), "snap/chromium/current/.pki/nssdb"), // Snapcraft
		"/etc/pki/nssdb", // CentOS 7
	}
}

var firefoxPaths = []string{
	"/usr/bin/firefox",
	"/usr/bin/firefox-nightly",
	"/usr/bin/firefox-developer-edition",
	"/snap/firefox",
	"/Applications/Firefox.app",
	"/Applications/FirefoxDeveloperEdition.app",
	"/Applications/Firefox Developer Edition.app",
	"/Applications/Firefox Nightly.app",
	"C:\\Program Files\\Mozilla Firefox",
}

func detectNSS() (nssFound nssState) {
	{
		allPaths := append(append([]string{}, nssDBs()...), firefoxPaths...)
		for _, path := range allPaths {
			if pathExists(path) {
				nssFound.hasNSS = true
				break
			}
		}

		switch runtime.GOOS {
		case "darwin":
			switch {
			case binaryExists("certutil"):
				nssFound.certutilPath, _ = exec.LookPath("certutil")
				nssFound.hasCertutil = true
			case binaryExists("/usr/local/opt/nss/bin/certutil"):
				// Check the default Homebrew path, to save executing Ruby. #135
				nssFound.certutilPath = "/usr/local/opt/nss/bin/certutil"
				nssFound.hasCertutil = true
			default:
				out, err := exec.Command("brew", "--prefix", "nss").Output()
				if err == nil {
					nssFound.certutilPath = filepath.Join(strings.TrimSpace(string(out)), "bin", "certutil")
					nssFound.hasCertutil = pathExists(nssFound.certutilPath)
				}
			}

		case "linux":
			if nssFound.hasCertutil = binaryExists("certutil"); nssFound.hasCertutil {
				nssFound.certutilPath, _ = exec.LookPath("certutil")
			}
		}
	}
	return nssFound
}

func (ca *CA) checkNSS() bool {
	nss := detectNSS()
	if !nss.hasCertutil {
		return false
	}
	success := true
	profiles := ca.forEachNSSProfile(func(profile string) error {
		err := exec.Command(nss.certutilPath, "-V", "-d", profile, "-u", "L", "-n", ca.UniqueName()).Run()
		if err != nil {
			success = false
		}
		return nil
	})
	return success && profiles != 0
}

func (ca *CA) installNSS() (bool, error) {
	nss := detectNSS()
	var failed error
	if ca.forEachNSSProfile(func(profile string) error {
		cmd := exec.Command(nss.certutilPath, "-A", "-d", profile, "-t", "C,,", "-n", ca.UniqueName(), "-i", filepath.Join(ca.Root, RootName))
		out, err := ca.execCertutil(cmd)
		failed = cmdErr(err, "certutil -A -d "+profile, out)
		return failed
	}) == 0 {
		ca.logf("ERROR: no %s security databases found", nssBrowsers)
		return false, nil
	}
	if failed != nil {
		return false, failed
	}
	if !ca.checkNSS() {
		ca.logf("Installing in %s failed. Please report the issue with details about your environment at https://github.com/FiloSottile/mkcert/issues/new 👎", nssBrowsers)
		ca.logf("Note that if you never started %s, you need to do that at least once.", nssBrowsers)
		return false, nil
	}
	return true, nil
}

func (ca *CA) uninstallNSS() error {
	nss := detectNSS()
	var failed error
	ca.forEachNSSProfile(func(profile string) error {
		err := exec.Command(nss.certutilPath, "-V", "-d", profile, "-u", "L", "-n", ca.UniqueName()).Run()
		if err != nil {
			return nil
		}
		cmd := exec.Command(nss.certutilPath, "-D", "-d", profile, "-n", ca.UniqueName())
		out, err := ca.execCertutil(cmd)
		failed = cmdErr(err, "certutil -D -d "+profile, out)
		return failed
	})
	return failed
}

func (ca *CA) execCertutil(cmd *exec.Cmd) ([]byte, error) {
	out, err := cmd.CombinedOutput()
	if err != nil && bytes.Contains(out, []byte("SEC_ERROR_READ_ONLY")) && runtime.GOOS != "windows" {
		origArgs := cmd.Args[1:]
		cmd = ca.commandWithSudo(cmd.Path)
		cmd.Args = append(cmd.Args, origArgs...)
		out, err = cmd.CombinedOutput()
	}
	return out, err
}

// forEachNSSProfile calls f for each NSS database; it stops at f's first error (mkcert
// exits there).
func (ca *CA) forEachNSSProfile(f func(profile string) error) (found int) {
	var profiles []string
	profiles = append(profiles, nssDBs()...)
	for _, ff := range firefoxProfiles() {
		pp, _ := filepath.Glob(ff)
		profiles = append(profiles, pp...)
	}
	for _, profile := range profiles {
		if stat, err := os.Stat(profile); err != nil || !stat.IsDir() {
			continue
		}
		var err error
		if pathExists(filepath.Join(profile, "cert9.db")) {
			err = f("sql:" + profile)
			found++
		} else if pathExists(filepath.Join(profile, "cert8.db")) {
			err = f("dbm:" + profile)
			found++
		}
		if err != nil {
			return found
		}
	}
	return
}
