# Create a VolumeSnapshot with all options

## Step 00

Create a 1 GiB Volume and a VolumeSnapshot with an explicit name, description,
volume reference, force flag, and two metadata entries. Verify all observed
fields, including available status, size, metadata, and the referenced volume ID.
The force flag is creation-only and has no status field.

Also validate that OpenStack uses the explicit name rather than the ORC name.
The resource spec is immutable, so there is no update scenario.

## Reference

https://k-orc.cloud/development/writing-tests/#create-full
