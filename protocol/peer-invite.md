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
keeps only its SHA-256, and the invite lasts 10 minutes; a new invite replaces
the open one.

`crook peer add` then takes two steps, and neither machine keeps the other
until both are done:

1. **Introduce**: [`peer-introduce-request.schema.json`](peer-introduce-request.schema.json),
   with the secret. The inviting machine binds the invite to the joining
   machine's id and key, and answers with its own identity, which must be the
   invite's.
2. **Confirm**: [`peer-confirm-request.schema.json`](peer-confirm-request.schema.json),
   signed with the joining machine's key over these four lines, joined by
   `\n` with no newline at the end:

   ```
   crook peer confirm
   <the inviting machine's id>
   <the joining machine's id>
   <the secret>
   ```

   The inviting machine keeps the joining one, and answers ok; the joining
   machine then keeps the inviting one.

Until the invite expires, the bound machine may repeat either step and gets
the same answer, so a step whose answer was lost is tried again. An invite
completes once, for one machine.
