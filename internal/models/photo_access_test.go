package models

import "testing"

func TestStoredPhotoName(t *testing.T) {
	for _, name := range []string{
		"feedings-12.jpg", "tummy-times-3.png", "head-circumference-7.webp", "milestone-4.gif", "milestones-4.jpg",
		"child-1-1765800000000000000.jpg", "photo-2-1765800000000000000.png",
		"feedings-12-0123456789abcdef.jpg", "child-1-0123456789abcdef.png", "photo-2-0123456789abcdef.webp",
		"bmi-1.jpg", "notes-99.png", "changes-5.jpg", "sleep-5.jpg", "pumping-5.jpg", "medications-5.jpg",
		"temperature-5.jpg", "weight-5.jpg", "height-5.jpg",
	} {
		if !StoredPhotoName(name) {
			t.Errorf("%q is a name the application gives its files", name)
		}
	}
	for _, name := range []string{
		"IMG_0001.jpg", "photo.jpg", "photo-.jpg", "photo-x.jpg", "child.png", "feedings-12.jpeg", "feedings-12.txt",
		"feedings-12", "xfeedings-12.jpg", "feedings-12.jpg.bak", "feedings-12-.jpg", "feedings-12-XYZ.jpg",
		"holiday-2026.jpg", "2026-01-01.jpg", "", "feedings-12.JPG",
	} {
		if StoredPhotoName(name) {
			t.Errorf("%q is not a name the application gives its files", name)
		}
	}
}

func TestSharedPhoto(t *testing.T) {
	tag := []PhotoOwner{{ChildID: 1, Feature: "photo"}}
	for _, c := range []struct {
		what string
		file PhotoFile
		want bool
	}{
		{"a file put there by hand", PhotoFile{Name: "IMG_0001.jpg"}, true},
		{"a gallery photo without tags", PhotoFile{Name: "photo-1-0123456789abcdef.jpg", InGallery: true}, true},
		{"a hand-placed gallery photo without tags", PhotoFile{Name: "IMG_0001.jpg", InGallery: true}, true},
		{"an entry photo whose entry is gone", PhotoFile{Name: "feedings-12.jpg"}, false},
		{"a profile picture nobody uses", PhotoFile{Name: "child-1-1765800000000000000.jpg"}, false},
		{"a gallery upload without its row", PhotoFile{Name: "photo-1-0123456789abcdef.jpg"}, false},
		{"a tagged file put there by hand", PhotoFile{Name: "IMG_0001.jpg", Owners: tag}, false},
		{"a tagged gallery photo", PhotoFile{Name: "photo-1-0123456789abcdef.jpg", InGallery: true, Owners: tag}, false},
	} {
		if got := c.file.Shared(); got != c.want {
			t.Errorf("%s: shared = %v, want %v", c.what, got, c.want)
		}
	}
}

func TestPhotoPermissions(t *testing.T) {
	// Child 1: feeding write, gallery read. Child 2: gallery write. Child 3:
	// assigned, with a role that allows nothing. Child 4: not assigned.
	user := &Permissions{children: map[int]map[string]string{
		1: {"feeding": "write", "photo": "read", "sleep": "none"},
		2: {"photo": "write"},
		3: {},
	}}
	admin := &Permissions{Admin: true}
	nobody := &Permissions{children: map[int]map[string]string{}}
	noGallery := &Permissions{children: map[int]map[string]string{1: {"feeding": "write"}}}

	owned := func(childID int, feature string) *PhotoFile {
		return &PhotoFile{Name: "x-1.jpg", Owners: []PhotoOwner{{ChildID: childID, Feature: feature}}}
	}
	shared := &PhotoFile{Name: "IMG_0001.jpg"}
	leftover := &PhotoFile{Name: "feedings-12.jpg"}

	for _, c := range []struct {
		what      string
		who       *Permissions
		file      *PhotoFile
		view, tag bool
	}{
		{"a feeding's photo, with access to feedings", user, owned(1, "feeding"), true, false},
		{"a sleep's photo, seen through the gallery", user, owned(1, "sleep"), true, false},
		{"a sleep's photo, without access to sleep or gallery", noGallery, owned(1, "sleep"), false, false},
		{"a tagged photo, gallery read", user, owned(1, "photo"), true, false},
		{"a tagged photo, gallery write", user, owned(2, "photo"), true, true},
		{"an entry photo of a child whose gallery one may write", user, owned(2, "weight"), true, true},
		{"a profile picture of an assigned child", user, owned(3, ProfilePicture), true, false},
		{"a profile picture of a child whose gallery one may write", user, owned(2, ProfilePicture), true, true},
		{"anything of a child with a role that allows nothing", user, owned(3, "feeding"), false, false},
		{"a tagged photo of such a child", user, owned(3, "photo"), false, false},
		{"anything of a child that is not assigned", user, owned(4, "feeding"), false, false},
		{"a profile picture of a child that is not assigned", user, owned(4, ProfilePicture), false, false},
		{"a tagged photo of a child that is not assigned", user, owned(4, "photo"), false, false},
		{"a shared photo, with a gallery to see it in", user, shared, true, true},
		{"a shared photo, without any gallery", noGallery, shared, false, true},
		{"a shared photo, without any child", nobody, shared, false, true},
		{"a photo that lost its owner", user, leftover, false, false},
		{"a photo that lost its owner, for an admin", admin, leftover, true, true},
		{"another child's photo, for an admin", admin, owned(4, "feeding"), true, true},
		{"a photo of two children, one of them assigned", user,
			&PhotoFile{Name: "x-1.jpg", Owners: []PhotoOwner{{4, "photo"}, {2, "photo"}}}, true, true},
	} {
		if got := c.who.CanViewPhoto(c.file); got != c.view {
			t.Errorf("%s: may view = %v, want %v", c.what, got, c.view)
		}
		if got := c.who.CanTagPhoto(c.file); got != c.tag {
			t.Errorf("%s: may tag = %v, want %v", c.what, got, c.tag)
		}
	}

	if got := user.ChildrenWith("photo", false); len(got) != 2 || got[0] != 1 || got[1] != 2 {
		t.Errorf("children with gallery read access: %v, want [1 2]", got)
	}
	if got := user.ChildrenWith("photo", true); len(got) != 1 || got[0] != 2 {
		t.Errorf("children with gallery write access: %v, want [2]", got)
	}
	if user.Level(1, "sleep") != "none" || user.Level(9, "feeding") != "none" || user.Level(1, "feeding") != "write" {
		t.Error("access levels are not what the role says")
	}
	if !user.HasChild(3) || user.HasChild(4) || !admin.HasChild(4) {
		t.Error("HasChild is not what the assignments say")
	}
}
