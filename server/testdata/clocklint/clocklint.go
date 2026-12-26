// SPDX-License-Identifier: AGPL-3.0-or-later

// Package clocklint breaks the clock rule on purpose. `make check-server` fails if
// the linter accepts it.
package clocklint

import stdtime "time"

// Now has the real clock under another name.
var Now = stdtime.Now
