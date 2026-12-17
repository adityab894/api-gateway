CREATE TABLE monitoring (
    asset_urn TEXT PRIMARY KEY,
    coverage TSTZMULTIRANGE NOT NULL
);

ALTER TABLE change_consumers ADD CONSTRAINT valid_consumer CHECK (
    btrim(consumer_name) <> '' AND btrim(owner) <> ''
    AND status IN ('unknown','notified','acknowledged','migrating','migrated','exempt','waived')
    AND (status NOT IN ('exempt','waived') OR btrim(approver) <> '')
) NOT VALID;
