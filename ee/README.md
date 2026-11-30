# ee

Enterprise features of Afluem will live here, under their own license, added
with the first such feature. Everything outside this directory is
Apache-2.0.

The rule for the boundary: code outside `ee/` holds the mechanism, and code
inside `ee/` holds the policy. Apache-2.0 code never checks a plan, a seat
count or a license key; it exposes extension points that `ee/` uses.
