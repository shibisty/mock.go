// Copyright 2018 The mkcert Authors. All rights reserved.
// Use of this source code is governed by a BSD-style
// license that can be found in third_party/mkcert.LICENSE.

package tlscert

import (
	"bytes"
	"crypto/sha1"
	"crypto/sha256"
	"crypto/x509"
	"encoding/hex"
	"hash"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
)

// javaState is what mkcert detects at start-up about Java ($JAVA_HOME); here it is detected
// on each use.
type javaState struct {
	hasJava     bool
	hasKeytool  bool
	javaHome    string
	cacertsPath string
	keytoolPath string
}

const storePass = "changeit"

func detectJava() (javaFound javaState) {
	{
		j := &javaFound
		if runtime.GOOS == "windows" {
			j.keytoolPath = filepath.Join("bin", "keytool.exe")
		} else {
			j.keytoolPath = filepath.Join("bin", "keytool")
		}

		if v := os.Getenv("JAVA_HOME"); v != "" {
			j.hasJava = true
			j.javaHome = v

			if pathExists(filepath.Join(v, j.keytoolPath)) {
				j.hasKeytool = true
				j.keytoolPath = filepath.Join(v, j.keytoolPath)
			}

			if pathExists(filepath.Join(v, "lib", "security", "cacerts")) {
				j.cacertsPath = filepath.Join(v, "lib", "security", "cacerts")
			}

			if pathExists(filepath.Join(v, "jre", "lib", "security", "cacerts")) {
				j.cacertsPath = filepath.Join(v, "jre", "lib", "security", "cacerts")
			}
		}
	}
	return javaFound
}

func (ca *CA) checkJava() (bool, error) {
	j := detectJava()
	if !j.hasKeytool {
		return false, nil
	}

	// exists returns true if the given x509.Certificate's fingerprint
	// is in the keytool -list output
	exists := func(c *x509.Certificate, h hash.Hash, keytoolOutput []byte) bool {
		h.Write(c.Raw)
		fp := strings.ToUpper(hex.EncodeToString(h.Sum(nil)))
		return bytes.Contains(keytoolOutput, []byte(fp))
	}

	keytoolOutput, err := exec.Command(j.keytoolPath, "-list", "-keystore", j.cacertsPath, "-storepass", storePass).CombinedOutput()
	if err != nil {
		return false, cmdErr(err, "keytool -list", keytoolOutput)
	}
	// keytool outputs SHA1 and SHA256 (Java 9+) certificates in uppercase hex
	// with each octet pair delimitated by ":". Drop them from the keytool output
	keytoolOutput = bytes.ReplaceAll(keytoolOutput, []byte(":"), nil)

	// pre-Java 9 uses SHA1 fingerprints
	s1, s256 := sha1.New(), sha256.New()
	return exists(ca.Cert, s1, keytoolOutput) || exists(ca.Cert, s256, keytoolOutput), nil
}

func (ca *CA) installJava() error {
	j := detectJava()
	args := []string{
		"-importcert", "-noprompt",
		"-keystore", j.cacertsPath,
		"-storepass", storePass,
		"-file", filepath.Join(ca.Root, RootName),
		"-alias", ca.UniqueName(),
	}

	out, err := ca.execKeytool(exec.Command(j.keytoolPath, args...))
	return cmdErr(err, "keytool -importcert", out)
}

func (ca *CA) uninstallJava() error {
	j := detectJava()
	args := []string{
		"-delete",
		"-alias", ca.UniqueName(),
		"-keystore", j.cacertsPath,
		"-storepass", storePass,
	}
	out, err := ca.execKeytool(exec.Command(j.keytoolPath, args...))
	if bytes.Contains(out, []byte("does not exist")) {
		return nil // cert didn't exist
	}
	return cmdErr(err, "keytool -delete", out)
}

func (ca *CA) execKeytool(cmd *exec.Cmd) ([]byte, error) {
	out, err := cmd.CombinedOutput()
	if err != nil && bytes.Contains(out, []byte("java.io.FileNotFoundException")) && runtime.GOOS != "windows" {
		origArgs := cmd.Args[1:]
		cmd = ca.commandWithSudo(cmd.Path)
		cmd.Args = append(cmd.Args, origArgs...)
		cmd.Env = []string{
			"JAVA_HOME=" + detectJava().javaHome,
		}
		out, err = cmd.CombinedOutput()
	}
	return out, err
}
