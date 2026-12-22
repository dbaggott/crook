# The peer invite

`crook peer invite` prints a one-time invite to its machine, and `crook peer
add` on another machine takes it whole:

```
crook-invite:<base64url of the JSON below, without padding>
```

```json
{"id": "…", "publicKey": "…", "address": "…", "secret": "…"}
```

`id`, `publicKey` and `address` are the inviting machine's, as
[`peer-introduce-result.schema.json`](peer-introduce-result.schema.json)
describes them. `secret` is 256 random bits in base64url. The inviting machine
keeps only its SHA-256, and accepts it once, within 10 minutes; a new invite
replaces the open one. `crook peer add` sends it in
[`peer-introduce-request.schema.json`](peer-introduce-request.schema.json), and
keeps the inviter only when the answer's id and key are the invite's.
