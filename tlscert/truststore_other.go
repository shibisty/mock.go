// Copyright 2018 The mkcert Authors. All rights reserved.
// Use of this source code is governed by a BSD-style
// license that can be found in third_party/mkcert.LICENSE.

//go:build !darwin && !linux && !windows

package tlscert

import "path/filepath"

// mkcert supports macOS, Linux and Windows; elsewhere the system store is left alone.

const nssBrowsers = "Firefox"

func firefoxProfiles() []string { return nil }

func certutilInstallHelp() string { return "" }

func (ca *CA) installPlatform() (bool, error) {
	ca.logf("Installing to the system store is not supported on this system 😣")
	ca.logf("You can also manually install the root certificate at %q.", filepath.Join(ca.Root, RootName))
	return false, nil
}

func (ca *CA) uninstallPlatform() (bool, error) { return false, nil }
