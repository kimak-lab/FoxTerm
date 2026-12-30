-- Only who has been registered can sign in: invited by their address, known to a directory, a member, or an operator.
-- Whoever is invited joins by signing in, and needs no link. See arrive in package orgs.

-- Everybody can until the server has its first operator, who has the code from its log.
CREATE FUNCTION may_sign_in(l text, a text) RETURNS boolean LANGUAGE sql STABLE SECURITY DEFINER SET search_path = public, pg_temp AS $$
  SELECT claimable()
    OR EXISTS (SELECT FROM persons p WHERE p.login = l AND (EXISTS (SELECT FROM operators o WHERE o.person = p.id)
      OR EXISTS (SELECT FROM members m WHERE m.person = p.id)
      OR EXISTS (SELECT FROM invitations i WHERE i.waiting = p.id AND i.expires > now())
      OR EXISTS (SELECT FROM directory_users u WHERE u.waiting = p.id)))
    OR EXISTS (SELECT FROM invitations i WHERE folded(i.email) = folded(a) AND i.expires > now())
    OR EXISTS (SELECT FROM directory_users u WHERE u.address = folded(a) AND u.active AND NOT u.gone AND u.member IS NULL)
$$;

-- The invitations for the address of whoever is signing in, as the hash of their secret. The newest comes first.
CREATE FUNCTION my_invitations() RETURNS SETOF text LANGUAGE sql STABLE SECURITY DEFINER SET search_path = public, pg_temp AS
  $$ SELECT i.secret FROM invitations i JOIN persons p ON p.id = scope('person') WHERE folded(i.email) = folded(p.email) AND i.expires > now() ORDER BY i.created DESC, i.id $$;
