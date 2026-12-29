# FoxTerm protocol

What the app and the [server](../server) say to each other, and how each checks it. It is a Go module of its own that only uses the standard library, under the [Apache License 2.0](../LICENSE) like the app. It must not import the server, which has another license.

| Package | Contents |
|---|---|
| `api` | Requests, answers, and errors |
| `proof` | Proof that a request comes from the key of a device: DPoP, [RFC 9449](https://www.rfc-editor.org/rfc/rfc9449) |
| `revocation` | The signed list of who is out |
| `cert` | Certificates that say which member of an organization a key belongs to |
| `testdata` | Examples that every later version must still accept |

The app updates itself, and servers are updated when whoever runs them does it. So:

- Ignore what you do not know, instead of refusing it.
- Never remove or reuse a field, an error code, or an address that a release has. Add new ones.
- Never change a file in `testdata`. Add a folder for a new version.
- Text for the purpose comes before everything that is signed, so that a signature for one thing is never good for another.
