-- Bei Unterordnern bleibt dataset leer. Eine ältere Version darf niemals
-- ersatzweise das ganze übergeordnete Dataset freigeben.
ALTER TABLE shares ADD COLUMN folder_path TEXT NOT NULL DEFAULT '';
ALTER TABLE shares ADD COLUMN folder_source TEXT NOT NULL DEFAULT '';
ALTER TABLE shares ADD COLUMN folder_inode INTEGER NOT NULL DEFAULT 0;
