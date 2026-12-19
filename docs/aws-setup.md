# AWS setup (night 4)

One private bucket and two IAM users: a write user for the Mac and a read-only user for the phone.
`scripts/aws-setup.sh` creates all of it. Never commit keys or the bucket name.
Both live in files outside the repo.

## Run it

```sh
brew install awscli
aws login                                   # opens the browser; sign in to your AWS account
scripts/aws-setup.sh bouncebox-songs-$(openssl rand -hex 4) us-east-1
```

- **Bucket name:** names are global, so the random suffix avoids collisions and makes it hard to guess.
- **Region:** use the one nearest you (e.g. `eu-west-2`, `us-west-2`).
- **`aws login`** gives the CLI short-lived admin credentials from your Console sign-in, so no long-lived
  admin keys get created. It needs AWS CLI 2.32 or later. If you sign in with IAM Identity Center, use
  `aws configure sso` instead.

At the end, the script prints the `s3:` block for `config.yaml`. Then run `go run .`, and the log should show
`s3: bucket … is reachable`.

The script is safe to re-run. It leaves existing resources alone, re-applies the policies, and only creates
an access key for a user that doesn't have one yet.

## What it creates

**Bucket:**
- Block Public Access is fully on, so nothing in it is ever public. The phone signs its requests.
- SSE-S3 encryption, ACLs disabled, no versioning.
- **No lifecycle rules.** The phone's library depends on old versions staying in the bucket.

**`bouncebox-mac`:** keys are saved to the `[bouncebox]` profile in `~/.aws/credentials` (mode 600). Its inline policy is `bouncebox-mac`:

```json
{
  "Version": "2012-10-17",
  "Statement": [
    {"Sid": "SongsAndCatalog", "Effect": "Allow",
     "Action": ["s3:PutObject", "s3:GetObject"],
     "Resource": ["arn:aws:s3:::BUCKET/songs/*", "arn:aws:s3:::BUCKET/catalog.json"]},
    {"Sid": "CheckBucket", "Effect": "Allow",
     "Action": "s3:ListBucket", "Resource": "arn:aws:s3:::BUCKET"}
  ]
}
```

- `GetObject` lets the daemon start from the S3 catalog when the local copy is missing.
  It also lets night 5 presign song URLs.
- `ListBucket` is what the startup check (`HeadBucket`) needs. It also makes a missing key return
  "not found" instead of "access denied".
- There's no `DeleteObject`: the daemon never deletes anything.

**`bouncebox-phone`:** keys are printed once. Save them in your password manager. They go into the app's settings in
milestone P2 (stored in the iOS Keychain), never on the Mac. Its inline policy is `bouncebox-phone`:

```json
{
  "Version": "2012-10-17",
  "Statement": [
    {"Sid": "ReadSongsAndCatalog", "Effect": "Allow", "Action": "s3:GetObject",
     "Resource": ["arn:aws:s3:::BUCKET/songs/*", "arn:aws:s3:::BUCKET/catalog.json"]}
  ]
}
```

## If the daemon logs a warning at startup

| Error contains | Likely cause |
|---|---|
| `failed to get shared config profile` | The `[bouncebox]` profile is missing from `~/.aws/credentials` |
| `StatusCode: 403` | Wrong bucket in `config.yaml`, or the key is brand new (wait a minute) |
| `StatusCode: 301` | Wrong `region` |
| `StatusCode: 404` | Typo in the bucket name |

## What ends up in the bucket

```
catalog.json             # every track and version; song names live here (private bucket only)
songs/<32 hex>.m4a       # one object per uploaded version; random keys, no names
```

Each bounce is about 5 MB, so storage costs a few cents a month.

## Starting over

Delete both users' access keys and inline policies, then the users. Empty the bucket, then delete it.
Remove `[bouncebox]` from `~/.aws/credentials`. The script doesn't do this, on purpose.
