#!/usr/bin/env bash
# Creates the bouncebox bucket and its two IAM users. See docs/aws-setup.md.
#
#   scripts/aws-setup.sh <bucket> <region>
#
# Run it signed in as an admin (`aws login`). Safe to re-run: existing
# resources are left alone and policies are re-applied. The Mac user's keys
# go into the [bouncebox] profile in ~/.aws/credentials; the phone user's
# keys are printed once for your password manager.
set -euo pipefail

BUCKET=${1:?usage: $0 <bucket> <region>}
REGION=${2:?usage: $0 <bucket> <region>}
PROFILE=bouncebox
MAC_USER=bouncebox-mac
PHONE_USER=bouncebox-phone

step() { printf '\n==> %s\n' "$*"; }

step "Checking admin sign-in"
aws sts get-caller-identity --query Arn --output text

step "Bucket $BUCKET in $REGION"
if aws s3api head-bucket --bucket "$BUCKET" 2>/dev/null; then
  echo "exists"
elif [ "$REGION" = us-east-1 ]; then
  aws s3api create-bucket --bucket "$BUCKET" --region "$REGION" >/dev/null
else
  aws s3api create-bucket --bucket "$BUCKET" --region "$REGION" \
    --create-bucket-configuration "LocationConstraint=$REGION" >/dev/null
fi
# Both are the defaults for new buckets; set explicitly so a re-run fixes drift.
aws s3api put-public-access-block --bucket "$BUCKET" --public-access-block-configuration \
  BlockPublicAcls=true,IgnorePublicAcls=true,BlockPublicPolicy=true,RestrictPublicBuckets=true
aws s3api put-bucket-encryption --bucket "$BUCKET" --server-side-encryption-configuration \
  '{"Rules":[{"ApplyServerSideEncryptionByDefault":{"SSEAlgorithm":"AES256"},
    "BlockedEncryptionTypes":{"EncryptionType":["SSE-C"]}}]}'
echo "public access blocked, SSE-S3 on, SSE-C blocked, no lifecycle rules"

objects="\"arn:aws:s3:::$BUCKET/songs/*\", \"arn:aws:s3:::$BUCKET/catalog.json\""

ensure_user() {
  if aws iam get-user --user-name "$1" >/dev/null 2>&1; then
    echo "user $1 exists"
  else
    aws iam create-user --user-name "$1" >/dev/null
    echo "created user $1"
  fi
}

step "Mac user (write)"
ensure_user "$MAC_USER"
aws iam put-user-policy --user-name "$MAC_USER" --policy-name bouncebox-mac --policy-document "{
  \"Version\": \"2012-10-17\",
  \"Statement\": [
    {\"Sid\": \"SongsAndCatalog\", \"Effect\": \"Allow\",
     \"Action\": [\"s3:PutObject\", \"s3:GetObject\"], \"Resource\": [$objects]},
    {\"Sid\": \"DeleteReplacedSongs\", \"Effect\": \"Allow\",
     \"Action\": \"s3:DeleteObject\", \"Resource\": \"arn:aws:s3:::$BUCKET/songs/*\"},
    {\"Sid\": \"CheckBucket\", \"Effect\": \"Allow\",
     \"Action\": \"s3:ListBucket\", \"Resource\": \"arn:aws:s3:::$BUCKET\"}
  ]
}"
echo "policy bouncebox-mac applied"
if aws configure get aws_access_key_id --profile "$PROFILE" >/dev/null 2>&1; then
  echo "profile [$PROFILE] already has a key; not creating another"
else
  read -r key secret < <(aws iam create-access-key --user-name "$MAC_USER" \
    --query 'AccessKey.[AccessKeyId,SecretAccessKey]' --output text)
  [ -n "${secret:-}" ] || { echo "creating an access key failed" >&2; exit 1; }
  aws configure set aws_access_key_id "$key" --profile "$PROFILE"
  aws configure set aws_secret_access_key "$secret" --profile "$PROFILE"
  aws configure set region "$REGION" --profile "$PROFILE"
  chmod 600 ~/.aws/credentials
  echo "saved the key to profile [$PROFILE] in ~/.aws/credentials"
fi

step "Phone user (read-only)"
ensure_user "$PHONE_USER"
aws iam put-user-policy --user-name "$PHONE_USER" --policy-name bouncebox-phone --policy-document "{
  \"Version\": \"2012-10-17\",
  \"Statement\": [
    {\"Sid\": \"ReadSongsAndCatalog\", \"Effect\": \"Allow\",
     \"Action\": \"s3:GetObject\", \"Resource\": [$objects]}
  ]
}"
echo "policy bouncebox-phone applied"
if [ "$(aws iam list-access-keys --user-name "$PHONE_USER" --query 'length(AccessKeyMetadata)' --output text)" != 0 ]; then
  echo "$PHONE_USER already has a key; not creating another"
else
  read -r key secret < <(aws iam create-access-key --user-name "$PHONE_USER" \
    --query 'AccessKey.[AccessKeyId,SecretAccessKey]' --output text)
  [ -n "${secret:-}" ] || { echo "creating an access key failed" >&2; exit 1; }
  cat <<EOF

  Phone keys. Save these in your password manager now; AWS won't show the secret again.
  They go into the player app's settings. Don't put them on the Mac.

    Access key ID:     $key
    Secret access key: $secret

EOF
fi

step "Checking the Mac profile can reach the bucket"
# New IAM keys can take a few seconds to work.
for i in 1 2 3 4 5 6; do
  if aws s3api head-bucket --bucket "$BUCKET" --profile "$PROFILE" 2>/dev/null; then
    echo "ok"
    cat <<EOF

Done. Put this in ~/Library/Application Support/bouncebox/config.yaml:

s3:
  bucket: $BUCKET
  region: $REGION
  profile: $PROFILE
EOF
    exit 0
  fi
  sleep 5
done
echo "profile [$PROFILE] can't reach $BUCKET yet; wait a minute and run: aws s3api head-bucket --bucket $BUCKET --profile $PROFILE" >&2
exit 1
