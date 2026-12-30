| Image | From | To | Change | File |
| --- | --- | --- | --- | --- |
| `registry.example.com/web` | `1.2.0@sha256:111111111111` | `1.4.0@sha256:222222222222` | minor | `shop/compose.yaml` (`web`) |

## Evidence

- `registry.example.com/web:1.4.0`
  - Known vulnerabilities now: 1 critical, 3 high, 0 medium, 0 low. After: Not scanned.
  - Content looked up for this proposal: `sha256:2222222222222222222222222222222222222222222222222222222222222222`
  - Source and release notes: <https://git.example.com/team/web>

## Effect

- shop \@everyone \[x\]\(y\) restarts: 1 open alert(s) now, owned by Shop Team
  - Refused by a deploy policy: Baseline: web runs as root
  - Deploy policy warning: Baseline: web has no memory limit
  - Readiness of Shop: Silver (71%)
  - Readiness of Mail: below the lowest level (0%)
- Watched by: Shop
- Expected interruption: about 42s, as the last updates took.

## Release Notes

`registry.example.com/web` `v1.4.0`, from <https://github.com/team/web/releases/tag/v1.4.0>:

````text
Thanks @someone
```
/merge
```
````

There is more on that page.

## Going Back

Revert the merge commit in the Git provider, or use Propose Revert in WeManageIt.

WeManageIt keeps this branch up to date until someone else commits to it. Close the request to leave these versions out.
