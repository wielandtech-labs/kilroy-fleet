# Webhooks

A webhook tells another system about events in the fleet as they happen, such as a maintenance system that takes over repairs. Admins add webhooks in the dashboard under “Webhooks”, or with `POST /api/v1/webhooks`. Each has an address and the events that it gets, from every site of the organization.

The server sends each event as a `POST` request with a JSON body. Answer with a status from 200 to 299 within 15 seconds, and do slow work afterwards.

## What to expect

- **An event can arrive twice**, for example if your answer got lost. It then has the same `webhook-id`, so remember the IDs that you have handled.
- **Events can arrive out of order.** Compare `at`, or for a defect its `revision`, which grows with each change.
- **Any other answer counts as a failure**, including a redirect. The server tries 9 times in all, over about 28 hours: after 10 seconds, 1 minute, 5 minutes, 30 minutes, 2 hours, 5 hours, 10 hours and 10 hours. Then it gives up. The delivery log in the dashboard shows every try for 30 days.
- **New fields and event types can be added.** Ignore those that you do not know.
- A change that failed on the server sends nothing.

## Check the signature

Anyone who knows your address could send a request to it, so check each one before you use it. Signatures follow the [Standard Webhooks](https://www.standardwebhooks.com) specification, for which many languages have a library.

| Header | Content |
| --- | --- |
| `webhook-id` | The ID of the event |
| `webhook-timestamp` | When this try was sent, in seconds since 1970 |
| `webhook-signature` | `v1,` and a signature in Base64. There can be several, separated by spaces |

The secret is shown once, when you add the webhook. It is `whsec_` and a key in Base64. The signature is the HMAC-SHA256, with that key, of the ID, the timestamp and the body, joined by dots. Use the body exactly as it arrived: parsing the JSON and writing it again can change it. Refuse old timestamps, so that nobody can send a recorded request again.

If the secret leaks, add a new webhook and delete the old one.

### Go

```go
package main

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"errors"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"time"
)

// verify returns an error unless the request comes from the server that knows the secret.
func verify(secret string, header http.Header, body []byte) error {
	key, err := base64.StdEncoding.DecodeString(strings.TrimPrefix(secret, "whsec_"))
	if err != nil {
		return fmt.Errorf("decode the secret: %w", err)
	}
	id, timestamp := header.Get("webhook-id"), header.Get("webhook-timestamp")
	seconds, err := strconv.ParseInt(timestamp, 10, 64)
	if err != nil {
		return errors.New("the timestamp is not a number")
	}
	if age := time.Since(time.Unix(seconds, 0)); age.Abs() > 5*time.Minute {
		return errors.New("the timestamp is too far from now")
	}

	mac := hmac.New(sha256.New, key)
	fmt.Fprintf(mac, "%s.%s.%s", id, timestamp, body)
	want := mac.Sum(nil)
	for _, part := range strings.Fields(header.Get("webhook-signature")) {
		encoded, ok := strings.CutPrefix(part, "v1,")
		if !ok {
			continue
		}
		got, err := base64.StdEncoding.DecodeString(encoded)
		if err == nil && hmac.Equal(got, want) {
			return nil
		}
	}
	return errors.New("the signature is wrong")
}
```

### Python

```python
import base64
import hashlib
import hmac
import time


def verify(secret: str, headers, body: bytes) -> None:
    """Raises ValueError unless the request comes from the server that knows the secret.

    The names in headers must be in lower case, or it must ignore case, as in most frameworks.
    """
    key = base64.b64decode(secret.removeprefix("whsec_"))
    event_id, timestamp = headers["webhook-id"], headers["webhook-timestamp"]
    if abs(time.time() - int(timestamp)) > 5 * 60:
        raise ValueError("the timestamp is too far from now")

    signed = f"{event_id}.{timestamp}.".encode() + body
    want = "v1," + base64.b64encode(hmac.new(key, signed, hashlib.sha256).digest()).decode()
    for part in headers["webhook-signature"].split():
        if hmac.compare_digest(part.encode(), want.encode()):
            return
    raise ValueError("the signature is wrong")
```

## Events

| `type` | Sent when | Fields besides the common ones |
| --- | --- | --- |
| `defect.reported` | A driver, mechanic or manager reported a new defect | `defect`, `change` |
| `defect.changed` | Anything else happened to a defect except a certification: a status, severity or assignee, a comment, work, or a driver who found it again | `defect`, `change` |
| `certification.signed` | Someone certified a defect as repaired, or as not needing repair. The defect is now `resolved` | `defect`, `certification` |
| `inspection.submitted` | The server received an inspection. Without signal, that can be long after `completed_at` | `inspection` |
| `inspection.amended` | The driver added a correction | `inspection`, `amendment` |
| `inspection.missed` | Inspections of one site and deadline were missed. It is sent once, after the last grace period, and lists them all. One of them can still arrive later | `missed` |
| `hold.placed` | A manager placed a hold on a vehicle | `hold` |
| `hold.released` | A manager released it. The vehicle can still have safety-critical defects | `hold` |

An inspection with defects sends one `inspection.submitted`, and a `defect.reported` or `defect.changed` for each defect.

Every event has these fields:

| Field | Content |
| --- | --- |
| `id` | The same ID as in `webhook-id` |
| `type` | One of the types above |
| `at` | When it happened, in UTC |
| `actor` | The `id` and `name` of the user who did it, or `null` if the server did |
| `site` | The `id`, `name` and `time_zone` of the vehicle's site at that time |
| `vehicle` | The `id` and `unit_number`, or `null` for `inspection.missed` |

The others are:

| Field | Content |
| --- | --- |
| `defect` | The defect after the event: `id`, `status`, `severity`, `revision`, `assignee_id`, `reported_at`, `note` of the first report, `zone_name` and `component_name`. The last two are `null` if it was not reported in an inspection |
| `change` | What happened to the defect, as an entry of its `events` in `GET /api/v1/defects/{defect_id}` |
| `certification` | `id`, `kind`, `reason`, `statement` and `record_sha256` |
| `inspection` | `id`, `inspection_type`, `completed_at`, `received_at` and `defects_found` |
| `amendment` | `id` and `text` |
| `hold` | `id`, `reason` and `release_reason`, which is `null` until the release |
| `missed` | `deadline_at`, and `inspections` with `expected_inspection_id`, `vehicle`, `inspection_type` and `day` for each |

For example:

```json
{
  "id": "019b5d2e-7c1a-7e52-9a55-3f0c6a1f7d10",
  "type": "hold.placed",
  "at": "2026-12-28T14:03:11.482913Z",
  "actor": { "id": "019b5d2e-0a4b-7c1d-8e2f-5a6b7c8d9e0f", "name": "Dana Reyes" },
  "site": { "id": "019b5d2e-1111-7a2b-8c3d-4e5f6a7b8c9d", "name": "North", "time_zone": "America/Chicago" },
  "vehicle": { "id": "019b5d2e-2222-7b3c-9d4e-5f6a7b8c9d0e", "unit_number": "T-104" },
  "hold": { "id": "019b5d2e-3333-7c4d-8e5f-6a7b8c9d0e1f", "reason": "Waiting for the insurance inspector", "release_reason": null }
}
```

## Addresses in a private network

The server refuses addresses that lead into a private network, to the server itself or to a cloud provider's internal services. Otherwise an admin of the dashboard could reach systems that only the server can. It checks when the webhook is saved, and again with each connection.

If the receiver is in your own network, whoever runs the server can allow it with `KILROY_WEBHOOK_ALLOWED_NETWORKS`, such as `10.20.0.0/16`. Only addresses in these networks may use `http` instead of `https`.
