// Copyright 2018 The mkcert Authors. All rights reserved.
// Use of this source code is governed by a BSD-style
// license that can be found in third_party/mkcert.LICENSE.

package tlscert

import (
	"crypto/x509"
	"fmt"
	"os"
	"os/exec"
	"os/user"
	"strings"
	"sync"
)

// The trust stores: Install, Uninstall and TrustNotes act on those named by $TRUST_STORES
// ("system", "nss", "java"; all by default).

// cmdError is mkcert's fatalIfCmdErr as an error.
type cmdError struct {
	cmd string
	err error
	out []byte
}

func (e *cmdError) Error() string {
	return fmt.Sprintf("failed to execute \"%s\": %s\n\n%s", e.cmd, e.err, e.out)
}

func (e *cmdError) Unwrap() error { return e.err }

func cmdErr(err error, cmd string, out []byte) error {
	if err == nil {
		return nil
	}
	return &cmdError{cmd: cmd, err: err, out: out}
}

// checkPlatform tells whether the system trusts the CA.
func (ca *CA) checkPlatform() bool {
	if ca.ignoreCheckFailure {
		return true
	}

	_, err := ca.Cert.Verify(x509.VerifyOptions{})
	return err == nil
}

func storeEnabled(name string) bool {
	stores := os.Getenv("TRUST_STORES")
	if stores == "" {
		return true
	}
	for _, store := range strings.Split(stores, ",") {
		if store == name {
			return true
		}
	}
	return false
}

func binaryExists(name string) bool {
	_, err := exec.LookPath(name)
	return err == nil
}

var sudoWarningOnce sync.Once

func (ca *CA) commandWithSudo(cmd ...string) *exec.Cmd {
	if u, err := user.Current(); err == nil && u.Uid == "0" {
		return exec.Command(cmd[0], cmd[1:]...)
	}
	if !binaryExists("sudo") {
		sudoWarningOnce.Do(func() {
			ca.logf(`Warning: "sudo" is not available, and mkcert is not running as root. The (un)install operation might fail. ⚠️`)
		})
		return exec.Command(cmd[0], cmd[1:]...)
	}
	return exec.Command("sudo", append([]string{"--prompt=Sudo password:", "--"}, cmd...)...)
}

// TrustNotes are mkcert's notes about trust stores the CA is not installed in, with the
// advice to run the install command, or nil when it is installed everywhere.
func (ca *CA) TrustNotes(installCommand string) ([]string, error) {
	var notes []string
	if storeEnabled("system") && !ca.checkPlatform() {
		notes = append(notes, "Note: the local CA is not installed in the system trust store.")
	}
	if nss := detectNSS(); storeEnabled("nss") && nss.hasNSS && certutilInstallHelp() != "" && !ca.checkNSS() {
		notes = append(notes, fmt.Sprintf("Note: the local CA is not installed in the %s trust store.", nssBrowsers))
	}
	if java := detectJava(); storeEnabled("java") && java.hasJava {
		ok, err := ca.checkJava()
		if err != nil {
			return notes, err
		}
		if !ok {
			notes = append(notes, "Note: the local CA is not installed in the Java trust store.")
		}
	}
	if len(notes) > 0 {
		notes = append(notes, fmt.Sprintf("Run \"%s\" for certificates to be trusted automatically ⚠️", installCommand))
	}
	return notes, nil
}

// Trusted tells whether the system trust store trusts the CA (the store Go's TLS clients
// and most programs use).
func (ca *CA) Trusted() bool { return ca.checkPlatform() }

// Install adds the CA to the trust stores. On Linux and macOS it runs commands with sudo,
// which may ask for a password; on Windows the system asks for confirmation. installCommand
// is what to tell the user to run again (mkcert -install).
func (ca *CA) Install(installCommand string) error {
	if storeEnabled("system") {
		if ca.checkPlatform() {
			ca.logf("The local CA is already installed in the system trust store! 👍")
		} else {
			ok, err := ca.installPlatform()
			if err != nil {
				return err
			}
			if ok {
				ca.logf("The local CA is now installed in the system trust store! ⚡️")
			}
			ca.ignoreCheckFailure = true // TODO: replace with a check for a successful install
		}
	}
	if nss := detectNSS(); storeEnabled("nss") && nss.hasNSS {
		if ca.checkNSS() {
			ca.logf("The local CA is already installed in the %s trust store! 👍", nssBrowsers)
		} else {
			installed := false
			if nss.hasCertutil {
				var err error
				if installed, err = ca.installNSS(); err != nil {
					return err
				}
			}
			switch {
			case nss.hasCertutil && installed:
				ca.logf("The local CA is now installed in the %s trust store (requires browser restart)! 🦊", nssBrowsers)
			case certutilInstallHelp() == "":
				ca.logf(`Note: %s support is not available on your platform. ℹ️`, nssBrowsers)
			case !nss.hasCertutil:
				ca.logf(`Warning: "certutil" is not available, so the CA can't be automatically installed in %s! ⚠️`, nssBrowsers)
				ca.logf(`Install "certutil" with "%s" and re-run "%s" 👈`, certutilInstallHelp(), installCommand)
			}
		}
	}
	if java := detectJava(); storeEnabled("java") && java.hasJava {
		installed, err := ca.checkJava()
		if err != nil {
			return err
		}
		if installed {
			ca.logf("The local CA is already installed in Java's trust store! 👍")
		} else {
			if java.hasKeytool {
				if err := ca.installJava(); err != nil {
					return err
				}
				ca.logf("The local CA is now installed in Java's trust store! ☕️")
			} else {
				ca.logf(`Warning: "keytool" is not available, so the CA can't be automatically installed in Java's trust store! ⚠️`)
			}
		}
	}
	ca.logf("")
	return nil
}

// Uninstall removes the CA from the trust stores (the CA itself stays). uninstallCommand is
// what to tell the user to run again (mkcert -uninstall).
func (ca *CA) Uninstall(uninstallCommand string) error {
	nss := detectNSS()
	if storeEnabled("nss") && nss.hasNSS {
		if nss.hasCertutil {
			if err := ca.uninstallNSS(); err != nil {
				return err
			}
		} else if certutilInstallHelp() != "" {
			ca.logf("")
			ca.logf(`Warning: "certutil" is not available, so the CA can't be automatically uninstalled from %s (if it was ever installed)! ⚠️`, nssBrowsers)
			ca.logf(`You can install "certutil" with "%s" and re-run "%s" 👈`, certutilInstallHelp(), uninstallCommand)
			ca.logf("")
		}
	}
	if java := detectJava(); storeEnabled("java") && java.hasJava {
		if java.hasKeytool {
			if err := ca.uninstallJava(); err != nil {
				return err
			}
		} else {
			ca.logf("")
			ca.logf(`Warning: "keytool" is not available, so the CA can't be automatically uninstalled from Java's trust store (if it was ever installed)! ⚠️`)
			ca.logf("")
		}
	}
	if storeEnabled("system") {
		ok, err := ca.uninstallPlatform()
		if err != nil {
			return err
		}
		if ok {
			ca.logf("The local CA is now uninstalled from the system trust store(s)! 👋")
			ca.logf("")
			return nil
		}
	}
	if storeEnabled("nss") && nss.hasCertutil {
		ca.logf("The local CA is now uninstalled from the %s trust store(s)! 👋", nssBrowsers)
		ca.logf("")
	}
	return nil
}
