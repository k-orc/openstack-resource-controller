# Check dependencies of imported VolumeSnapshots

## Step 00

Create an unmanaged Volume matching an external volume name, and an unmanaged
VolumeSnapshot filtering only by that Volume reference. Verify that the snapshot
waits for the Volume to become available.

## Step 01

Create a managed Volume and snapshot that do not match the referenced Volume.
Verify that the trap snapshot becomes available without satisfying the import.

## Step 02

Create the matching managed Volume and snapshot. Verify that the imported
snapshot has the same ID as the matching snapshot, differs from the trap, and
reports the expected volume ID, size, name, and available status. Verify that
import has not added a snapshot deletion guard to the unmanaged Volume.

## Step 03

Delete the unmanaged Volume and verify that it disappears while the imported
snapshot still exists. Its managed counterpart keeps the OpenStack volume alive.

## Step 04

Delete the unmanaged snapshot and verify that its ORC object disappears. The
managed snapshot and volume are cleaned up with the test namespace.

## Reference

https://k-orc.cloud/development/writing-tests/#import-dependency
