# Update Limit

## Step 00

Create a Limit using only mandatory fields.

## Step 01

Update all mutable fields.

## Step 02

Revert the resource to its original value and verify that the resulting object matches its state when first created.

## Step 03

Disable the domain to allow it to be deleted.

The API validation suite tests that an existing Limit cannot switch from
`projectRef` to `domainRef`.
