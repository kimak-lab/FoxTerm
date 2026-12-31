-- What the role of the API may do. This runs after every migration, with its name in place of api_role.
REVOKE ALL ON ALL TABLES IN SCHEMA public FROM api_role;
REVOKE ALL ON ALL FUNCTIONS IN SCHEMA public FROM PUBLIC;
GRANT USAGE ON SCHEMA public TO api_role;
GRANT EXECUTE ON ALL FUNCTIONS IN SCHEMA public TO api_role;
GRANT SELECT ON schema_version TO api_role;
GRANT SELECT, INSERT ON persons, devices TO api_role;
GRANT UPDATE (name, email, verified, confirmed) ON persons TO api_role;
GRANT UPDATE (name, system, token, seen, revoked) ON devices TO api_role;
GRANT SELECT ON operators TO api_role;
GRANT SELECT, INSERT, DELETE ON organizations TO api_role;
GRANT UPDATE (number, signed, signed_epoch, signed_number, review, wiki) ON organizations TO api_role;
GRANT SELECT, INSERT, DELETE ON members TO api_role;
GRANT UPDATE (role, generation) ON members TO api_role;
GRANT SELECT, INSERT, DELETE ON invitations TO api_role;
GRANT UPDATE (waiting) ON invitations TO api_role;
GRANT SELECT, INSERT, UPDATE, DELETE ON revoked TO api_role;
GRANT SELECT, INSERT, DELETE ON hosts, shares TO api_role;
GRANT UPDATE (member, addresses, port, relay, own) ON hosts TO api_role;
GRANT SELECT ON relay_usage TO api_role;
GRANT SELECT, INSERT, DELETE ON groups, group_members, group_shares TO api_role;
GRANT UPDATE (name) ON groups TO api_role;
GRANT SELECT, INSERT ON policies TO api_role;
GRANT UPDATE (max_role, max_days, confirm_agents, no_screens, no_wiki_agents) ON policies TO api_role;
GRANT SELECT ON log TO api_role;
GRANT SELECT, INSERT, DELETE ON directories, directory_groups, directory_group_members TO api_role;
GRANT UPDATE (token, maker) ON directories TO api_role;
GRANT UPDATE (external, changed) ON directory_groups TO api_role;
GRANT SELECT, DELETE ON directory_users TO api_role;
-- Not member: only connect_directory says who somebody is.
GRANT INSERT (org, id, user_name, external, email, address, display, given, family, active) ON directory_users TO api_role;
GRANT UPDATE (user_name, external, email, address, display, given, family, active, gone, waiting, refused, changed) ON directory_users TO api_role;
GRANT SELECT, INSERT (org, id, parent, place, title, body, change) ON wiki_pages TO api_role;
-- Not revision, editor, or gone: those are for write_wiki and wipe_wiki.
GRANT UPDATE (parent, place, title, body, change, deleted, deleted_by, deleted_with) ON wiki_pages TO api_role;
GRANT SELECT ON wiki_revisions TO api_role;
