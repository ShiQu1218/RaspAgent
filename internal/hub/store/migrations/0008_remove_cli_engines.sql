DELETE FROM engines WHERE json_extract(definition, '$.type') = 'cli';
