-- Changes no table and no row. Schema 11 exists so that a 0.9 program, which knows schema 10 and refuses a newer one, never opens a database this version has opened: such a project may have moved its map to .trail/ files, which 0.9 cannot see, and its writes would go where nothing reads them.
-- The way back for a project that never moved: stop the server and delete this version's row from schema_version.
SELECT 1;
