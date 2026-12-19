# AWS setup (night 4)

One private bucket and two IAM users: a write user for the Mac and a read-only user for the phone.
These steps use the AWS Console, because the AWS CLI isn't required. Replace `BUCKET` with your bucket name everywhere.
Never commit keys or the bucket name. Both go in files outside the repo.

## 1. Bucket

S3 → **Create bucket**:

| Setting | Value |
|---|---|
| Name | `bouncebox-songs-` + 8 random characters (`openssl rand -hex 4`). Bucket names are global, and a random suffix makes the name hard to guess. |
| Region | The one nearest you. It goes in `config.yaml` as `s3.region` (e.g. `us-east-1`, `eu-west-2`). |
| Object Ownership | ACLs disabled (the default) |
| Block *all* public access | **On** (the default). The phone signs its requests, so nothing is ever public. |
| Bucket Versioning | Off |
| Default encryption | SSE-S3 (the default) |

Add **no lifecycle rules**. The phone's library depends on old versions staying in the bucket.

## 2. Mac user (write)

IAM → **Users** → **Create user** `bouncebox-mac`. Leave console access off.
Under **Attach policies directly** → **Create policy** → JSON, paste the policy below and name it `bouncebox-mac`:

```json
{
  "Version": "2012-10-17",
  "Statement": [
    {
      "Sid": "SongsAndCatalog",
      "Effect": "Allow",
      "Action": ["s3:PutObject", "s3:GetObject"],
      "Resource": ["arn:aws:s3:::BUCKET/songs/*", "arn:aws:s3:::BUCKET/catalog.json"]
    },
    {
      "Sid": "CheckBucket",
      "Effect": "Allow",
      "Action": "s3:ListBucket",
      "Resource": "arn:aws:s3:::BUCKET"
    }
  ]
}
```

- `GetObject` lets the daemon start from the S3 catalog when the local copy is missing.
  It also lets night 5 presign song URLs.
- `ListBucket` is what the startup check (`HeadBucket`) needs. It also makes a missing
  key return "not found" instead of "access denied".
- There's no `DeleteObject`: the daemon never deletes anything.

Then open the user → **Security credentials** → **Create access key** → *Application running outside AWS*.
Copy both keys into `~/.aws/credentials` (create the file if it's missing):

```ini
[bouncebox]
aws_access_key_id = AKIA...
aws_secret_access_key = ...
```

```sh
chmod 600 ~/.aws/credentials
```

## 3. Phone user (read-only)

Create the user the same way: `bouncebox-phone`, with a policy named `bouncebox-phone`:

```json
{
  "Version": "2012-10-17",
  "Statement": [
    {
      "Sid": "ReadSongsAndCatalog",
      "Effect": "Allow",
      "Action": "s3:GetObject",
      "Resource": ["arn:aws:s3:::BUCKET/songs/*", "arn:aws:s3:::BUCKET/catalog.json"]
    }
  ]
}
```

Create its access key and keep it in your password manager. It goes into the app's settings
in milestone P2, where it's stored in the iOS Keychain. It doesn't go on the Mac.

## 4. Point the daemon at it

In `~/Library/Application Support/bouncebox/config.yaml` (copy it from `config.example.yaml`):

```yaml
s3:
  bucket: BUCKET
  region: us-east-1
  profile: bouncebox
```

Run `go run .`. The log should show `s3: bucket BUCKET is reachable`. If it shows a warning instead:

| Error contains | Likely cause |
|---|---|
| `failed to get shared config profile` | The `[bouncebox]` section is missing from `~/.aws/credentials` |
| `StatusCode: 403` | The policy isn't attached, or `BUCKET` in the policy doesn't match |
| `StatusCode: 301` | Wrong `region` |
| `StatusCode: 404` | Typo in the bucket name |

## What ends up in the bucket

```
catalog.json             # every track and version; song names live here (private bucket only)
songs/<32 hex>.m4a       # one object per uploaded version; random keys, no names
```

Each bounce is about 5 MB, so storage costs a few cents a month.
