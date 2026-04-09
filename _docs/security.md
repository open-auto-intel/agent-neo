# Security

## Agent Identity

Each Neo has an ECDSA P-256 key pair. Auto-generated on first boot. Private key at `~/.config/neo/identity.key`.

`neo admin trust <public-key>` adds to the trusted keyring. `neo admin revoke` removes.

## Gossip Encryption

ECDH ephemeral session keys (in memory only). Swarm secret for bulk encryption, rotates via gossip (FIFO). Missed rotation → prove ECDSA identity → peer re-shares.

## Safety Gates

Config-driven: which services need human approval, which actions are autonomous. Neo never self-modifies without approval.

## File Sandboxing

`file-write` restricted to configured service directories. `.git/`, `vendor/`, `go.mod` blocked.

## SSH Whitelisting

`ssh-exec` runs fixed diagnostic operations only. No arbitrary commands.

## OAuth SSO

`neo login` opens browser for OAuth/OIDC. Binary auth — you're an admin or you're nobody. No roles.
