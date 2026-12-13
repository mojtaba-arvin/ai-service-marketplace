-- PRICE-004 follow-up: preserve the identity of price menus after immutable references exist.
-- A menu's category/service identity is historical data once referenced by either
-- an immutable price version or an immutable service package.
--
-- Reference INSERTs take FOR SHARE on the menu row. Identity UPDATEs take FOR
-- UPDATE before checking both reference tables. The conflicting row locks close
-- the race where an INSERT and an identity UPDATE could both observe no reference.

CREATE INDEX IF NOT EXISTS service_packages_price_menu_idx
    ON service_packages(price_menu_id);

CREATE OR REPLACE FUNCTION lock_service_price_menu_for_price_version_insert()
RETURNS trigger
LANGUAGE plpgsql
AS $price_version_menu_lock$
BEGIN
    PERFORM 1
      FROM service_price_menus
     WHERE id = NEW.menu_id
     FOR SHARE;

    -- The FK remains responsible for rejecting a missing menu row.
    RETURN NEW;
END;
$price_version_menu_lock$;

DROP TRIGGER IF EXISTS service_price_versions_menu_identity_lock
    ON service_price_versions;
CREATE TRIGGER service_price_versions_menu_identity_lock
BEFORE INSERT ON service_price_versions
FOR EACH ROW
EXECUTE FUNCTION lock_service_price_menu_for_price_version_insert();

CREATE OR REPLACE FUNCTION lock_service_price_menu_for_package_insert()
RETURNS trigger
LANGUAGE plpgsql
AS $package_menu_lock$
BEGIN
    PERFORM 1
      FROM service_price_menus
     WHERE id = NEW.price_menu_id
     FOR SHARE;

    -- The FK remains responsible for rejecting a missing menu row.
    RETURN NEW;
END;
$package_menu_lock$;

DROP TRIGGER IF EXISTS service_packages_menu_identity_lock
    ON service_packages;
CREATE TRIGGER service_packages_menu_identity_lock
BEFORE INSERT ON service_packages
FOR EACH ROW
EXECUTE FUNCTION lock_service_price_menu_for_package_insert();

CREATE OR REPLACE FUNCTION guard_referenced_service_price_menu_identity_update()
RETURNS trigger
LANGUAGE plpgsql
AS $menu_identity_guard$
BEGIN
    IF NEW.category_id IS NOT DISTINCT FROM OLD.category_id
       AND NEW.service_code IS NOT DISTINCT FROM OLD.service_code THEN
        RETURN NEW;
    END IF;

    -- The UPDATE statement already owns a row lock. Re-acquiring it explicitly
    -- documents the ordering contract: acquire the conflicting lock before
    -- inspecting references, then reject if either immutable reference exists.
    PERFORM 1
      FROM service_price_menus
     WHERE id = OLD.id
     FOR UPDATE;

    IF EXISTS (
        SELECT 1
          FROM service_price_versions
         WHERE menu_id = OLD.id
    ) OR EXISTS (
        SELECT 1
          FROM service_packages
         WHERE price_menu_id = OLD.id
    ) THEN
        RAISE EXCEPTION
            'service price menu category/service identity is immutable after it is referenced'
            USING ERRCODE = '23514',
                  CONSTRAINT = 'service_price_menus_referenced_identity_immutable';
    END IF;

    RETURN NEW;
END;
$menu_identity_guard$;

DROP TRIGGER IF EXISTS service_price_menus_referenced_identity_immutable
    ON service_price_menus;
CREATE TRIGGER service_price_menus_referenced_identity_immutable
BEFORE UPDATE OF category_id, service_code ON service_price_menus
FOR EACH ROW
EXECUTE FUNCTION guard_referenced_service_price_menu_identity_update();
