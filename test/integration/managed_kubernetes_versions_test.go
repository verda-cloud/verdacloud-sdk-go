// Copyright 2026 Verda Cloud Oy
//
// Licensed under the Apache License, Version 2.0 (the "License");
// you may not use this file except in compliance with the License.
// You may obtain a copy of the License at
//
//     http://www.apache.org/licenses/LICENSE-2.0
//
// Unless required by applicable law or agreed to in writing, software
// distributed under the License is distributed on an "AS IS" BASIS,
// WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
// See the License for the specific language governing permissions and
// limitations under the License.

package integration

import (
	"strconv"
	"strings"
	"testing"

	"github.com/verda-cloud/verdacloud-sdk-go/pkg/verda"
)

// This file has no build tag, so `make test` checks without credentials
// which versions TestManagedKubernetesLifecycle creates and upgrades with.

// pickMk8sUpgradePath picks from versions, sorted newest first, the version
// to create a cluster with and the one to upgrade it to. upgrade is the
// newest version; initial is the newest older version with the same major
// and a minor at most one below. Without one, initial is the newest version
// and upgrade is empty.
func pickMk8sUpgradePath(versions []string) (initial, upgrade string) {
	newest := versions[0]
	major, minor, ok := mk8sMajorMinor(newest)
	if !ok {
		return newest, ""
	}
	for _, v := range versions[1:] {
		vMajor, vMinor, ok := mk8sMajorMinor(v)
		if ok && vMajor == major && minor-vMinor <= 1 && verda.CompareKubernetesVersions(v, newest) < 0 {
			return v, newest
		}
	}
	return newest, ""
}

// mk8sMajorMinor parses the major and minor numbers of a version such as
// "1.37.4" or "v1.37.0-rc.1".
func mk8sMajorMinor(version string) (major, minor int, ok bool) {
	parts := strings.SplitN(strings.TrimPrefix(strings.TrimSpace(version), "v"), ".", 3)
	if len(parts) < 2 {
		return 0, 0, false
	}
	major, majorErr := strconv.Atoi(parts[0])
	minor, minorErr := strconv.Atoi(strings.SplitN(parts[1], "-", 2)[0])
	return major, minor, majorErr == nil && minorErr == nil
}

func TestPickMk8sUpgradePath(t *testing.T) {
	for name, tc := range map[string]struct {
		versions         []string
		initial, upgrade string
	}{
		"single version":        {[]string{"1.37.4"}, "1.37.4", ""},
		"patch upgrade":         {[]string{"1.37.4", "1.37.2", "1.36.9"}, "1.37.2", "1.37.4"},
		"one minor upgrade":     {[]string{"1.37.4", "1.36.9", "1.35.9"}, "1.36.9", "1.37.4"},
		"minor gap":             {[]string{"1.37.4", "1.35.9"}, "1.37.4", ""},
		"major gap":             {[]string{"2.0.1", "1.37.4"}, "2.0.1", ""},
		"unparsable newest":     {[]string{"latest", "1.37.4"}, "latest", ""},
		"unparsable older":      {[]string{"1.37.4", "stable", "1.37.1"}, "1.37.1", "1.37.4"},
		"pre-release of newest": {[]string{"1.37.0", "1.37.0-rc.1"}, "1.37.0-rc.1", "1.37.0"},
	} {
		initial, upgrade := pickMk8sUpgradePath(tc.versions)
		if initial != tc.initial || upgrade != tc.upgrade {
			t.Errorf("%s: pickMk8sUpgradePath(%v) = (%q, %q), want (%q, %q)", name, tc.versions, initial, upgrade, tc.initial, tc.upgrade)
		}
	}
}
