# Scrobbler for cliamp 3

A WebAssembly playback hook for [cliamp](https://github.com/bjarneo/cliamp), supporting Last.fm, ListenBrainz and Libre.fm independently or together. The Last.fm behavior is based on [aloglu/cliamp-scrobble](https://github.com/aloglu/cliamp-scrobble), the MIT-licensed Lua plugin.

## Build and install

Requires cliamp 3 with plugin commands and Go 1.26 or later. From this directory:

```powershell
cliamp plugins install demoded\cliamp-plugin-scrobbler
```

## Connect Last.fm

Create a [Last.fm API application](https://www.last.fm/api/account/create) to obtain a key and shared secret.

Close cliamp, copy the appropriate script next to the cliamp executable, and run it from that directory:

Windows ([auth-lastfm.ps1](scripts/auth-lastfm.ps1)):

```powershell
.\auth-lastfm.ps1
```

Linux ([auth-lastfm.sh](scripts/auth-lastfm.sh)):

```bash
sh ./auth-lastfm.sh
```

Enter your Last.fm API key and shared secret in the setup form, save with `Ctrl+S`, and exit with `q`. Approve the request in your browser, then press Enter in the terminal. The script closes its temporary cliamp session when finished.

To run the script from another directory, pass the executable path: `-CliampPath path\to\cliamp.exe` on Windows, or as the first argument on Linux, for example `sh ./auth-lastfm.sh /usr/local/bin/cliamp`. The scripts are distributed with the source; installing `scrobbler.wasm` alone does not install them.

For the manual flow, run `cliamp setup scrobbler`, save your API key and shared secret, start cliamp, and run from another terminal:

```powershell
cliamp plugins call scrobbler lastfm-auth-start
```

Open the URL shown by the command if your browser does not open automatically, sign in and approve the application. Then run:

```powershell
cliamp plugins call scrobbler lastfm-auth-finish
cliamp plugins call scrobbler status
```

The session key and API secret are stored in cliamp's plugin credential store. cliamp protects this file with filesystem permissions; it is not encrypted. Do not share the authorization URL while authorization is pending, or share the credentials file. The API key and secret belong to your own Last.fm application. Your Last.fm account can revoke an application's authorization.

## Connect ListenBrainz

Copy your user token from [ListenBrainz settings](https://listenbrainz.org/settings/). Close cliamp, run `cliamp setup scrobbler`, enter it in **ListenBrainz user token**, save with `Ctrl+S`, and restart cliamp. No Last.fm credentials are needed if you only use ListenBrainz. If both services are configured, listens go to both. Set **ListenBrainz enabled** to `false` to pause ListenBrainz submissions and retries. The token is stored in cliamp's plugin credential store, which is protected by filesystem permissions but is not encrypted. `cliamp plugins call scrobbler status` reports whether a token is configured and the number of queued ListenBrainz listens; it does not validate the token.

## Connect Libre.fm

Libre.fm is disabled by default. Close cliamp, copy the appropriate script next to the cliamp executable, and run it from that directory:

Windows ([auth-librefm.ps1](scripts/auth-librefm.ps1)):

```powershell
.\auth-librefm.ps1
```

Linux ([auth-librefm.sh](scripts/auth-librefm.sh)):

```bash
sh ./auth-librefm.sh
```

Set **Libre.fm enabled** to `true`, save with `Ctrl+S`, and exit setup. The script starts a temporary cliamp session and guides you through Libre.fm authorization. Like the Last.fm scripts, these accept a cliamp executable path when run elsewhere.

Alternatively, run `cliamp setup scrobbler`, enable Libre.fm, save, and start cliamp. From another terminal, start authorization:

```sh
cliamp plugins call scrobbler librefm-auth-start
```

Open the URL returned by the command, sign in to Libre.fm and approve access. Then run:

```sh
cliamp plugins call scrobbler librefm-auth-finish
cliamp plugins call scrobbler status
```

No Last.fm API credentials are needed for Libre.fm. The session key is stored in cliamp's plugin credential store, protected by filesystem permissions but not encrypted. Set **Libre.fm enabled** to `false` in `cliamp setup scrobbler` and restart cliamp to pause Libre.fm submissions and retries. Pending listens must be delivered before switching to a different Libre.fm account. If Libre.fm imports listens from Last.fm, avoid enabling both paths for the same playback to prevent duplicates.

## Playback

- Last.fm defaults to 0.5 (50% of actual playback); configure a value greater than 0 and up to 1 in setup. ListenBrainz and Libre.fm submit after 50% or four minutes of actual playback, whichever comes first.
- Non-radio tracks must have an artist, title and a known duration over 30 seconds. Forward seeks and pauses do not count as listening. Non-radio tracks with unknown durations are skipped.
- Radio streams without a known duration are tracked separately when they provide changing `Artist - Title` metadata. Scrobbler sends now-playing updates immediately and submits each song after two minutes of observed playback; paused time does not count. Set `radio_enabled` to `false` in setup to disable this. Songs without recognizable metadata are skipped. Because a radio song's duration is unknown, the two-minute threshold can be less than half the song; Last.fm and ListenBrainz recommend at least half the duration or four minutes, whichever comes first.
- Before sending metadata to Last.fm, the plugin removes the first `|` and everything after it from titles, text in parentheses or square brackets from titles, and a trailing `- Topic` from artists. This removes details such as `(Official Video)`, `(Live)` and `[Remix]`.
- A track title containing a colon, hyphen, en dash or em dash is split at the first such character into artist and title, replacing the source's artist or channel name. Both sides must be nonempty. Bracketed text is removed before this split.
- Optional now-playing updates are disabled by default; enable `now_playing` in setup.
- `Alt+H` toggles the current track's Last.fm love state. Loving a valid track before the threshold also scrobbles it, matching the reference plugin. cliamp 3 reserves the original `*` shortcut for ratings.
- `&` toggles automatic scrobbling and now-playing for the current cliamp session. The love shortcut remains available.
- Failed submissions remain in separate service queues in the plugin data store, up to 1,000 entries per service. cliamp retries one queued submission per service per minute while enabled; use `cliamp plugins call scrobbler retry` for a manual attempt. A scrobble explicitly ignored by Last.fm is removed and logged. Authentication and API errors need to be resolved before retries can succeed.

Commands require cliamp to be running. `cliamp plugins logs scrobbler` shows diagnostic messages. Avoid enabling another Last.fm scrobbler for the same playback source, as that can create duplicate scrobbles.

## Custom metadata rules

The plugin includes built-in default rules. To use custom rules, copy the sample [scrobbler-rules.toml](scrobbler-rules.toml) to a location you can edit. It includes a global example that removes a trailing `vinyl` and a YouTube-specific equipment suffix rule. Start cliamp and leave it running, then open another terminal to send the file's contents to Scrobbler.

On Windows, with PowerShell open in the directory containing `cliamp.exe` and the rules file:

```powershell
& '.\cliamp.exe' plugins call scrobbler rules-set (
    Get-Content -Raw -LiteralPath '.\scrobbler-rules.toml'
)
```

On Linux, with a terminal open in the directory containing `cliamp` and the rules file:

```sh
./cliamp plugins call scrobbler rules-set "$(cat ./scrobbler-rules.toml)"
```

If the executable or rules file is elsewhere, replace its relative path with the appropriate path. Scrobbler validates the complete file before storing it; invalid rules or a storage failure leave the previous rules active. Valid rules take effect immediately and survive restarts. The editable file is your source copy: run the command again after changing it. `cliamp plugins call scrobbler rules-get` prints the stored text, and `cliamp plugins call scrobbler rules-clear` removes custom rules and restores the built-in rules; neither command alters the file or the scrobble queue. Rules share cliamp's 1 MiB plugin store with the queue, and operating-system command-line size limits may be smaller.

If you used an earlier version with `rules_file`, import that file once using the command above. Its existing `rules_file` setting is no longer read; the file is not deleted. By default, the applicable embedded rules run first, followed by global custom rules. Profile rules can also run before the embedded rules, as described below. If saved rules cannot be read or are invalid on startup, the plugin logs the error and uses the defaults.

A `replace` rule changes one field (`title`, `artist` or `album`):

```toml
[[rule]]
name = "Remove remaster label"
enabled = true
type = "replace"
field = "title"
pattern = '(?i)\s*\(remastered \d{4}\)$'
replacement = ''
```

An `extract` rule matches a `source` field and can set `artist`, `title`, or both using captures such as `$1` or `${1}`. See the artist and title rule in [src/default-rules.toml](src/default-rules.toml). Set `enabled = false` to skip a rule. For `replace`, `repeat = true` repeats the replacement while it shortens the text, up to 32 passes. A rule that would leave the artist or title empty keeps the previous values; extraction is applied only if both resulting values are nonempty.

For example, this extracts both values from `Artist / Song`:

```toml
[[rule]]
name = "Extract artist and title"
type = "extract"
source = "title"
pattern = '^(.+) / (.+)$'
artist = '$1'
title = '$2'
```

Each rule supports these fields:

| Field | Purpose |
|---|---|
| `name` | Optional description used in previews and errors; unnamed rules are numbered. |
| `enabled` | Optional boolean; defaults to `true`. |
| `type` | Required: `replace` or `extract`. |
| `pattern` | Required regular expression, up to 4,096 bytes. |
| `field` | Required for `replace`: `artist`, `title`, or `album`. |
| `replacement` | Required for `replace`; may be empty and may use captured groups such as `$1`. |
| `repeat` | Optional for `replace`; defaults to `false`. |
| `source` | Required for `extract`: `artist`, `title`, or `album`. |
| `artist`, `title` | For `extract`, at least one is required. Each supplies a replacement using regex captures; an omitted field keeps its value. |
| `stage` | Optional for `[[profile.rule]]` only: `before` or `after`; defaults to `after`. |

Keep `replace` fields and `extract` fields in their respective rule types. Unknown fields, invalid patterns, or incompatible options cause the entire custom file to be rejected. Replacement results longer than 16,384 bytes are ignored.

Patterns use Go's RE2-based `regexp` syntax; lookaround and regex backreferences are not supported in patterns. Captures can be referenced in replacements. For details, see [Go's regex syntax](https://pkg.go.dev/regexp/syntax). The rules text may contain up to 100 profiles and 100 rules in total.

With cliamp running, preview the rules actually loaded by the plugin without contacting Last.fm:

```sh
cliamp plugins call scrobbler rules-test "Channel" "Artist - Song (Official Video)"
```

An optional third argument supplies the album. The output shows the metadata after every rule and the final result.

### Source-specific profiles

cliamp v3 does not expose a provider ID in playback events. Profiles therefore match the original track path or URL using `path_pattern`. Add profiles to your custom rules file:

```toml
[[profile]]
name = "Spotify"
path_pattern = '^spotify:'
use_defaults = false

[[profile.rule]]
name = "Remove deluxe suffix"
type = "replace"
field = "title"
pattern = '(?i)\s*\(deluxe\)$'
replacement = ''

[[profile]]
name = "YouTube"
path_pattern = '^https?://((www|m|music)\.)?(youtube\.com|youtu\.be)/'
use_defaults = true
```

Each profile requires `name` and a `path_pattern` regex; `use_defaults` is optional and defaults to `true`. The first matching custom profile wins, and its `[[profile.rule]]` entries belong only to that profile. Their `stage` determines execution order:

1. Profile rules with `stage = "before"`, in their listed order.
2. Embedded rules, unless the profile sets `use_defaults = false`. YouTube paths use the embedded YouTube rules; other paths use the general defaults.
3. Global custom `[[rule]]` entries, in their listed order.
4. Profile rules with `stage = "after"` or no `stage`, in their listed order.

For example, `stage = "before"` can remove a suffix before the embedded artist/title split. `stage` cannot be used on a global `[[rule]]`. When `use_defaults = false`, only the embedded rules are skipped; global custom and profile rules still run. A custom profile takes precedence over the built-in YouTube profile. With no custom match, a recognizable YouTube path gets the embedded YouTube rules; otherwise the general defaults apply. Global custom rules follow either set. A missing track path uses the general defaults and global rules.

For recognizable YouTube URLs and `ytsearch:` paths, Scrobbler uses the built-in [YouTube rules](src/youtube-rules.toml), adapted from Web Scrobbler's metadata-filter 3.3.0. These target common video decorations while retaining labels such as `(Remix)`; they replace the general embedded rules for those paths. Global custom rules still run afterwards. This is an adaptation, not the full Web Scrobbler browser connector: cliamp does not expose YouTube page descriptions or chapters in plugin events. See [third-party notices](THIRD-PARTY-NOTICES.md).

Paths are not guaranteed to identify the provider: sources may use resolved stream URLs, and the same URL can be played from different providers. Match only paths you have verified. To preview a profile, provide album and path as the third and fourth arguments:

```sh
cliamp plugins call scrobbler rules-test "Artist" "Song (Live)" "" "spotify:track:example"
```

The preview reports the selected profile without printing the path. Import your edited rules again to update the active rules.

The plugin uses cliamp v3 playback-state events rather than the old plugin's configurable polling interval. Existing Lua configuration and its offline cache are not automatically migrated.

## Tests

```powershell
go test ./...
cliamp plugins build .
cliamp plugins test .\scrobbler.wasm
```

The unit tests use a fake host and service responses; they do not make live scrobbles. Real authorization and playback tests require accounts with the services being tested.

## License

Scrobbler is licensed under the [MIT License](LICENSE). See [third-party notices](THIRD-PARTY-NOTICES.md) and the licenses in `vendor/` for included dependencies and adapted code.
