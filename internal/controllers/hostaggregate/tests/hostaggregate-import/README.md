# Import HostAggregate

## Step 00

Import a hostaggregate that matches all fields in the filter, and verify it is waiting for the external resource to be created.

## Step 01

Create a hostaggregate whose name is a superstring of the one specified in the import filter, otherwise matching the filter, and verify that it's not being imported.

## Step 02

Create a hostaggregate matching the filter and verify that the observed status on the imported hostaggregate corresponds to the spec of the created hostaggregate.
Also, confirm that it does not adopt any hostaggregate whose name is a superstring of its own.

## Reference

https://k-orc.cloud/development/writing-tests/#import
