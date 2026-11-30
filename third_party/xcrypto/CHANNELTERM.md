# SSH dependency provenance and maintenance

ChannelTerm uses the packages it imports from golang.org/x/crypto v0.57.0. The upstream module checksum is `h1:3ZVCjf8Ggz7zneR/EHRVx68Ctf+2pmIMP2UFhh9cC6M=`. The source subset follows `go mod vendor` for the root module on all platforms. Retain the upstream module files, BSD license, PATENTS and distribution notice. [Upstream source](https://go.googlesource.com/crypto/+/refs/tags/v0.57.0/)

The local changes are in `ssh/file_view.go`, `ssh/mux.go` and `ssh/channel.go`. A file client has a private multiplexor and a separate channel-ID namespace. The authenticated parent routes channel packets and owns a single bounded-lifetime writer. Cancellation wakes local waiters without waiting for a server reply. Late confirmations are acknowledged and closed on the original channel ID. A physical disconnect wakes all clients and joins the writer. Transport, authentication, host-key verification and the application-level SCP/SFTP protocols use the pinned implementations.

On update, verify the replacement against the new upstream checksum, refresh the imported package subset and review packet ownership, channel-ID reuse, open/close replies, rekeying, windows and shutdown ordering before replaying the changes. Preserve the upstream attribution for the memory transport and channel-pair test fixture. Run `go test -race golang.org/x/crypto/ssh`, the repository suite, the MCP authenticated-transfer tests and all release targets. Upstream version scans must also cover the pinned original dependency explicitly because the main module uses a local replacement.

## Security maintenance

The primary terminal also uses a private channel namespace, with one reserved wire ID outside
the file quota. Its input queue preserves packet order across stdout, stderr and control.
Terminal payload is charged against the advertised receive window. Control messages have
independent byte and packet ceilings. Queue space is allocated on demand. Include fragmented
terminal output and simultaneous terminal/file quota tests when reviewing this patch.

In the SSH sources, `// ChannelTerm:` marks each local change in the upstream
`channel.go` and `mux.go`. A file-level marker identifies each local
`file_view*.go` file. The fixture header names the upstream test file from
which its helpers were taken. Keep these markers with the corresponding changes
when updating the pinned version.

The SSH Transport maintainer owns the local delta. At every upstream security
notice, dependency update and release candidate, compare the pinned version to
the Go vulnerability database and review newer SSH API and mux changes. Record
the advisory ID, affected package and symbols, fixed release, client/server
reachability and disposition. Block release on applicable unfixed advisories or
an incomplete advisory review. CI checks the original upstream SSH package
version separately because a local module replacement can hide its version.

For an update, verify the upstream module zip against the Go checksum database
and go.sum, regenerate the dependency subset, compare every included file and
preserve LICENSE, PATENTS and third-party notices. Review unchanged files as
upstream and account for each local hunk. Retire the fork when upstream can
cancel both pending opens and established I/O on the already authenticated
connection independently of the PTY. An OpenSSH ControlMaster requires a
different connection owner and authentication lifecycle.

For each update use the complete upstream SSH test package with the local
implementation overlaid, plus native Windows/Linux test, vet, race and the six
release builds. Exercise SCP/SFTP profile and live grants, both login methods,
actual rekey with a stream cipher, late open/close, pending writes, server
quota, disconnect, takeover and normal repeated channel reuse. The file reader
must bound both byte and packet counts. Treat peer channel IDs as unavailable
until close is ordered in both directions. Never derive close bookkeeping from
a buffer after passing it to the cipher. A silent peer can reserve all 16 wire
IDs for this connection; surface capacity exhaustion and keep the PTY alive.
