-- Usage: psql -v password_hash="<bcrypt hash>" -f create_platform_admin.sql
-- Prefer SUPER_ADMIN_PASSWORD in .env: the API then creates the account at startup.
INSERT INTO users (id, email, password_hash, full_name, phone, role, is_verified, approval_status)
VALUES (
  gen_random_uuid(),
  'superadmin@ayaletrans.com',
  :'password_hash',
  'Super Admin',
  '+243000000000',
  'platform_admin',
  true,
  'approved'
);