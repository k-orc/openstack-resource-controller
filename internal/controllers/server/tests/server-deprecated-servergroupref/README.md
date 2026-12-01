# Create a server with the deprecated serverGroupRef

## Step 00

Create a server using the deprecated top-level `spec.resource.serverGroupRef`
field, as written for ORC v2, referencing a server group that does not exist
yet. Verify that the server is waiting for the server group to be created.

## Step 01

Create the server group, and verify that the server becomes available and is
a member of the server group.
