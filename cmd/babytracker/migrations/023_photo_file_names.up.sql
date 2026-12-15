-- An entry's photo is the name of a file in the photos directory, set by the
-- server when the photo is uploaded. Clear anything else (a path, a dot-file)
-- and make the columns refuse such values from now on.

UPDATE bmi SET photo = ''
    WHERE photo LIKE '.%' OR strpos(photo, '/') > 0 OR strpos(photo, chr(92)) > 0;
ALTER TABLE bmi ADD CONSTRAINT bmi_photo_file_name
    CHECK (photo NOT LIKE '.%' AND strpos(photo, '/') = 0 AND strpos(photo, chr(92)) = 0);

UPDATE changes SET photo = ''
    WHERE photo LIKE '.%' OR strpos(photo, '/') > 0 OR strpos(photo, chr(92)) > 0;
ALTER TABLE changes ADD CONSTRAINT changes_photo_file_name
    CHECK (photo NOT LIKE '.%' AND strpos(photo, '/') = 0 AND strpos(photo, chr(92)) = 0);

UPDATE feedings SET photo = ''
    WHERE photo LIKE '.%' OR strpos(photo, '/') > 0 OR strpos(photo, chr(92)) > 0;
ALTER TABLE feedings ADD CONSTRAINT feedings_photo_file_name
    CHECK (photo NOT LIKE '.%' AND strpos(photo, '/') = 0 AND strpos(photo, chr(92)) = 0);

UPDATE head_circumference SET photo = ''
    WHERE photo LIKE '.%' OR strpos(photo, '/') > 0 OR strpos(photo, chr(92)) > 0;
ALTER TABLE head_circumference ADD CONSTRAINT head_circumference_photo_file_name
    CHECK (photo NOT LIKE '.%' AND strpos(photo, '/') = 0 AND strpos(photo, chr(92)) = 0);

UPDATE height SET photo = ''
    WHERE photo LIKE '.%' OR strpos(photo, '/') > 0 OR strpos(photo, chr(92)) > 0;
ALTER TABLE height ADD CONSTRAINT height_photo_file_name
    CHECK (photo NOT LIKE '.%' AND strpos(photo, '/') = 0 AND strpos(photo, chr(92)) = 0);

UPDATE medications SET photo = ''
    WHERE photo LIKE '.%' OR strpos(photo, '/') > 0 OR strpos(photo, chr(92)) > 0;
ALTER TABLE medications ADD CONSTRAINT medications_photo_file_name
    CHECK (photo NOT LIKE '.%' AND strpos(photo, '/') = 0 AND strpos(photo, chr(92)) = 0);

UPDATE milestones SET photo = ''
    WHERE photo LIKE '.%' OR strpos(photo, '/') > 0 OR strpos(photo, chr(92)) > 0;
ALTER TABLE milestones ADD CONSTRAINT milestones_photo_file_name
    CHECK (photo NOT LIKE '.%' AND strpos(photo, '/') = 0 AND strpos(photo, chr(92)) = 0);

UPDATE notes SET photo = ''
    WHERE photo LIKE '.%' OR strpos(photo, '/') > 0 OR strpos(photo, chr(92)) > 0;
ALTER TABLE notes ADD CONSTRAINT notes_photo_file_name
    CHECK (photo NOT LIKE '.%' AND strpos(photo, '/') = 0 AND strpos(photo, chr(92)) = 0);

UPDATE pumping SET photo = ''
    WHERE photo LIKE '.%' OR strpos(photo, '/') > 0 OR strpos(photo, chr(92)) > 0;
ALTER TABLE pumping ADD CONSTRAINT pumping_photo_file_name
    CHECK (photo NOT LIKE '.%' AND strpos(photo, '/') = 0 AND strpos(photo, chr(92)) = 0);

UPDATE sleep SET photo = ''
    WHERE photo LIKE '.%' OR strpos(photo, '/') > 0 OR strpos(photo, chr(92)) > 0;
ALTER TABLE sleep ADD CONSTRAINT sleep_photo_file_name
    CHECK (photo NOT LIKE '.%' AND strpos(photo, '/') = 0 AND strpos(photo, chr(92)) = 0);

UPDATE temperature SET photo = ''
    WHERE photo LIKE '.%' OR strpos(photo, '/') > 0 OR strpos(photo, chr(92)) > 0;
ALTER TABLE temperature ADD CONSTRAINT temperature_photo_file_name
    CHECK (photo NOT LIKE '.%' AND strpos(photo, '/') = 0 AND strpos(photo, chr(92)) = 0);

UPDATE tummy_times SET photo = ''
    WHERE photo LIKE '.%' OR strpos(photo, '/') > 0 OR strpos(photo, chr(92)) > 0;
ALTER TABLE tummy_times ADD CONSTRAINT tummy_times_photo_file_name
    CHECK (photo NOT LIKE '.%' AND strpos(photo, '/') = 0 AND strpos(photo, chr(92)) = 0);

UPDATE weight SET photo = ''
    WHERE photo LIKE '.%' OR strpos(photo, '/') > 0 OR strpos(photo, chr(92)) > 0;
ALTER TABLE weight ADD CONSTRAINT weight_photo_file_name
    CHECK (photo NOT LIKE '.%' AND strpos(photo, '/') = 0 AND strpos(photo, chr(92)) = 0);
