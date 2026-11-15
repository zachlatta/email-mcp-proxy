BEGIN;
CREATE TABLE IF NOT EXISTS proxy_state (
 id integer PRIMARY KEY CHECK (id=1),
 state jsonb NOT NULL
);
INSERT INTO proxy_state VALUES (1,'{"Accounts":{},"Grants":{},"Clients":{},"Proposals":{}}') ON CONFLICT DO NOTHING;
COMMIT;
