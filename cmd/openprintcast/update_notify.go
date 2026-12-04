package main

import "github.com/ilyasaftr/OpenPrintCast/internal/updatecheck"

// Wording of the update notice. The constant ID makes a newer notice
// replace one still shown.
const (
	updateNoticeID     = "update-available"
	updateNoticeTitle  = "Update available"
	updateNoticeFormat = "OpenPrintCast %s is ready to download."
)

// updateAnnouncer tells the user once per version, in this run, that an
// update exists.
type updateAnnouncer struct {
	notifier  notifier
	locale    func() string
	announced string // tag of the last version announced
}

// Announce posts the notice for release unless it is the version the user
// skipped or was already announced. It reports whether it posted.
func (a *updateAnnouncer) Announce(release updatecheck.Release, skipped string) bool {
	if release.Tag == skipped || release.Tag == a.announced {
		return false
	}
	a.announced = release.Tag
	locale := "en"
	if a.locale != nil {
		locale = a.locale()
	}
	a.notifier.Notify(userNotice{
		ID: updateNoticeID, Title: localize(locale, updateNoticeTitle),
		Body: localizeFormat(locale, updateNoticeFormat, release.Tag),
	})
	return true
}
