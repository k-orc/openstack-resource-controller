# Import VolumeSnapshot with multiple matching resources

## Step 00

Create a 1 GiB Volume and two snapshots with distinct names and the same unique
description. Wait for both snapshots to become available.

## Step 01

Import by their shared description. Verify that the ambiguous match produces a
terminal InvalidConfiguration condition instead of importing either snapshot.

All resources are managed by ORC and cleaned up with the test namespace.

## Reference

https://k-orc.cloud/development/writing-tests/#import-error
