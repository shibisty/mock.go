package postman

import (
	"fmt"
	"math"
	"strconv"
	"strings"
	"time"

	"faker"

	"mock/internal/jsonv"
)

// This file ports the dynamic variables of postman-collection 5.3.1
// (lib/superstring/dynamic-variables.js): {{$guid}}, {{$timestamp}}, {{$randomInt}} and the
// {{$random...}} family. Postman draws them from faker.js 5.5.3; mock draws them from
// faker.go (faker.js 10.6.0), method by method, so the values have the same shape but come
// from newer data.

// dynamicGen is one variable's generator.
type dynamicGen func(g *generator) string

// generator draws the values of dynamic variables.
type generator struct {
	f      *faker.Faker
	random func() float64 // Math.random
	now    func() time.Time
}

func (g *generator) call(tag string) string {
	v, err := g.f.Generate(tag)
	if err != nil {
		panic(fmt.Sprintf("postman: dynamic variable: %v", err))
	}
	return jsString(v)
}

// number is faker.datatype.number({min, max}): an integer in [min, max].
func (g *generator) number(min, max int) int {
	return min + int(math.Floor(g.random()*float64(max-min+1)))
}

func (g *generator) pick(list []string) string { return list[g.number(0, len(list)-1)] }

// jsString is String(value) in JavaScript, with dates in UTC.
func jsString(v any) string {
	switch x := v.(type) {
	case string:
		return x
	case time.Time:
		return jsDateString(x)
	case bool:
		return strconv.FormatBool(x)
	case int:
		return strconv.Itoa(x)
	case int64:
		return strconv.FormatInt(x, 10)
	case float64:
		return jsonv.NumberString(x)
	case []string:
		return strings.Join(x, ",")
	case []any:
		parts := make([]string, len(x))
		for i, e := range x {
			parts[i] = jsString(e)
		}
		return strings.Join(parts, ",")
	case fmt.Stringer:
		return x.String()
	}
	return fmt.Sprint(v)
}

// jsDateString is Date.prototype.toString in the UTC time zone.
func jsDateString(t time.Time) string {
	return t.UTC().Format("Mon Jan 02 2006 15:04:05") + " GMT+0000 (Coordinated Universal Time)"
}

func fakerTag(tag string) dynamicGen { return func(g *generator) string { return g.call(tag) } }

func imageTag(category string) dynamicGen {
	return fakerTag("image.urlLoremFlickr:category=" + category)
}

// dynamicVariables are the variables in the order postman-collection lists them.
var dynamicVariables = []struct {
	name string
	gen  dynamicGen
}{
	{"$guid", func(g *generator) string { return g.call("string.uuid") }},
	{"$timestamp", func(g *generator) string {
		return strconv.FormatInt(int64(math.Round(float64(g.now().UnixMilli())/1000)), 10)
	}},
	{"$isoTimestamp", func(g *generator) string { return g.now().UTC().Format("2006-01-02T15:04:05.000Z") }},
	{"$randomInt", func(g *generator) string { return strconv.Itoa(int(g.random() * 1001)) }},
	{"$randomPhoneNumber", func(g *generator) string { return g.phone() }},
	{"$randomPhoneNumberExt", func(g *generator) string { return strconv.Itoa(g.number(1, 99)) + "-" + g.phone() }},
	{"$randomLocale", func(g *generator) string { return g.pick(dynamicLocales) }},
	{"$randomWords", func(g *generator) string {
		n := g.number(2, 5)
		words := make([]string, n)
		for i := range words {
			words[i] = g.call("word.sample")
		}
		return strings.Join(words, " ")
	}},
	{"$randomFilePath", func(g *generator) string { return g.pick(dynamicDirectoryPaths) + "/" + g.call("system.fileName") }},
	{"$randomDirectoryPath", func(g *generator) string { return g.pick(dynamicDirectoryPaths) }},
	{"$randomCity", fakerTag("location.city")},
	{"$randomStreetName", fakerTag("location.street")},
	{"$randomStreetAddress", fakerTag("location.streetAddress")},
	{"$randomCountry", fakerTag("location.country")},
	{"$randomCountryCode", fakerTag("location.countryCode")},
	{"$randomLatitude", fakerTag("location.latitude")},
	{"$randomLongitude", fakerTag("location.longitude")},
	{"$randomColor", fakerTag("color.human")},
	{"$randomDepartment", fakerTag("commerce.department")},
	{"$randomProductName", fakerTag("commerce.productName")},
	{"$randomProductAdjective", fakerTag("commerce.productAdjective")},
	{"$randomProductMaterial", fakerTag("commerce.productMaterial")},
	{"$randomProduct", fakerTag("commerce.product")},
	{"$randomCompanyName", fakerTag("company.name")},
	{"$randomCompanySuffix", func(g *generator) string { return g.pick([]string{"Inc", "and Sons", "LLC", "Group"}) }},
	{"$randomCatchPhrase", fakerTag("company.catchPhrase")},
	{"$randomBs", fakerTag("company.buzzPhrase")},
	{"$randomCatchPhraseAdjective", fakerTag("company.catchPhraseAdjective")},
	{"$randomCatchPhraseDescriptor", fakerTag("company.catchPhraseDescriptor")},
	{"$randomCatchPhraseNoun", fakerTag("company.catchPhraseNoun")},
	{"$randomBsAdjective", fakerTag("company.buzzAdjective")},
	{"$randomBsBuzz", fakerTag("company.buzzVerb")},
	{"$randomBsNoun", fakerTag("company.buzzNoun")},
	{"$randomDatabaseColumn", fakerTag("database.column")},
	{"$randomDatabaseType", fakerTag("database.type")},
	{"$randomDatabaseCollation", fakerTag("database.collation")},
	{"$randomDatabaseEngine", fakerTag("database.engine")},
	{"$randomDatePast", fakerTag("date.past")},
	{"$randomDateFuture", fakerTag("date.future")},
	{"$randomDateRecent", fakerTag("date.recent")},
	{"$randomMonth", fakerTag("date.month")},
	{"$randomWeekday", fakerTag("date.weekday")},
	{"$randomBankAccount", fakerTag("finance.accountNumber")},
	{"$randomBankAccountName", fakerTag("finance.accountName")},
	{"$randomCreditCardMask", func(g *generator) string { return g.digits(4) }},
	{"$randomPrice", fakerTag("finance.amount")},
	{"$randomTransactionType", fakerTag("finance.transactionType")},
	{"$randomCurrencyCode", fakerTag("finance.currencyCode")},
	{"$randomCurrencyName", fakerTag("finance.currencyName")},
	{"$randomCurrencySymbol", func(g *generator) string {
		for {
			if s := g.call("finance.currencySymbol"); s != "" {
				return s
			}
		}
	}},
	{"$randomBitcoin", fakerTag("finance.bitcoinAddress")},
	{"$randomBankAccountIban", fakerTag("finance.iban")},
	{"$randomBankAccountBic", fakerTag("finance.bic")},
	{"$randomAbbreviation", fakerTag("hacker.abbreviation")},
	{"$randomAdjective", fakerTag("hacker.adjective")},
	{"$randomNoun", fakerTag("hacker.noun")},
	{"$randomVerb", fakerTag("hacker.verb")},
	{"$randomIngverb", fakerTag("hacker.ingverb")},
	{"$randomPhrase", fakerTag("hacker.phrase")},
	{"$randomAvatarImage", fakerTag("image.avatar")},
	{"$randomImageUrl", fakerTag("image.url")},
	{"$randomAbstractImage", imageTag("abstract")},
	{"$randomAnimalsImage", imageTag("animals")},
	{"$randomBusinessImage", imageTag("business")},
	{"$randomCatsImage", imageTag("cats")},
	{"$randomCityImage", imageTag("city")},
	{"$randomFoodImage", imageTag("food")},
	{"$randomNightlifeImage", imageTag("nightlife")},
	{"$randomFashionImage", imageTag("fashion")},
	{"$randomPeopleImage", imageTag("people")},
	{"$randomNatureImage", imageTag("nature")},
	{"$randomSportsImage", imageTag("sports")},
	{"$randomTransportImage", imageTag("transport")},
	{"$randomImageDataUri", fakerTag("image.dataUri")},
	{"$randomEmail", fakerTag("internet.email")},
	{"$randomExampleEmail", fakerTag("internet.exampleEmail")},
	{"$randomUserName", fakerTag("internet.username")},
	{"$randomProtocol", fakerTag("internet.protocol")},
	{"$randomUrl", func(g *generator) string { return g.call("internet.protocol") + "://" + g.call("internet.domainName") }},
	{"$randomDomainName", fakerTag("internet.domainName")},
	{"$randomDomainSuffix", fakerTag("internet.domainSuffix")},
	{"$randomDomainWord", fakerTag("internet.domainWord")},
	{"$randomIP", fakerTag("internet.ipv4")},
	{"$randomIPV6", fakerTag("internet.ipv6")},
	{"$randomUserAgent", fakerTag("internet.userAgent")},
	{"$randomHexColor", func(g *generator) string { return "#" + g.call("string.hexadecimal:length=6,casing=lower,prefix=") }},
	{"$randomMACAddress", fakerTag("internet.mac")},
	{"$randomPassword", fakerTag("internet.password")},
	{"$randomLoremWord", fakerTag("lorem.word")},
	{"$randomLoremWords", fakerTag("lorem.words")},
	{"$randomLoremSentence", fakerTag("lorem.sentence")},
	{"$randomLoremSlug", fakerTag("lorem.slug")},
	{"$randomLoremSentences", fakerTag("lorem.sentences")},
	{"$randomLoremParagraph", fakerTag("lorem.paragraph")},
	{"$randomLoremParagraphs", fakerTag("lorem.paragraphs")},
	{"$randomLoremText", fakerTag("lorem.text")},
	{"$randomLoremLines", fakerTag("lorem.lines")},
	{"$randomFirstName", fakerTag("person.firstName")},
	{"$randomLastName", fakerTag("person.lastName")},
	{"$randomFullName", fakerTag("person.fullName")},
	{"$randomJobTitle", fakerTag("person.jobTitle")},
	{"$randomNamePrefix", fakerTag("person.prefix")},
	{"$randomNameSuffix", fakerTag("person.suffix")},
	{"$randomJobDescriptor", fakerTag("person.jobDescriptor")},
	{"$randomJobArea", fakerTag("person.jobArea")},
	{"$randomJobType", fakerTag("person.jobType")},
	{"$randomUUID", fakerTag("string.uuid")},
	{"$randomBoolean", func(g *generator) string { return strconv.FormatBool(g.number(0, 1) == 1) }},
	{"$randomWord", fakerTag("word.sample")},
	{"$randomAlphaNumeric", fakerTag("string.alphanumeric")},
	{"$randomFileName", fakerTag("system.fileName")},
	{"$randomCommonFileName", fakerTag("system.commonFileName")},
	{"$randomMimeType", fakerTag("system.mimeType")},
	{"$randomCommonFileType", fakerTag("system.commonFileType")},
	{"$randomCommonFileExt", fakerTag("system.commonFileExt")},
	{"$randomFileType", fakerTag("system.fileType")},
	{"$randomFileExt", fakerTag("system.fileExt")},
	{"$randomSemver", fakerTag("system.semver")},
}

var dynamicByName = func() map[string]dynamicGen {
	m := make(map[string]dynamicGen, len(dynamicVariables))
	for _, v := range dynamicVariables {
		m[v.name] = v.gen
	}
	return m
}()

// DynamicVariables lists the names of Postman's dynamic variables ({{$guid}},
// {{$randomFullName}}, ...) that example responses may use.
func DynamicVariables() []string {
	names := make([]string, len(dynamicVariables))
	for i, v := range dynamicVariables {
		names[i] = v.name
	}
	return names
}

// phone is faker.phone.phoneNumberFormat(0): "###-###-####" with no 0 or 1 at the start
// of the area code and the exchange.
func (g *generator) phone() string {
	d := func() byte { return byte('0' + g.number(0, 9)) }
	b := []byte{byte('0' + g.number(2, 9)), d(), d(), '-', byte('0' + g.number(2, 9)), d(), d(), '-', d(), d(), d(), d()}
	return string(b)
}

func (g *generator) digits(n int) string {
	b := make([]byte, n)
	for i := range b {
		b[i] = byte('0' + g.number(0, 9))
	}
	return string(b)
}

var dynamicLocales = []string{"af", "am", "an", "ar", "ast", "az", "be", "bg", "bh", "bn", "br", "bs", "ca", "ceb", "ckb", "co", "cs", "cy", "da", "de", "el", "en", "eo", "es", "et", "eu", "fa", "fi", "fil", "fo", "fr", "fy", "ga", "gd", "gl", "gn", "gu", "ha", "haw", "he", "hi", "hmn", "hr", "ht", "hu", "hy", "ia", "id", "ig", "is", "it", "ja", "jv", "ka", "kk", "km", "kn", "ko", "ku", "ky", "la", "lb", "ln", "lo", "lt", "lv", "mg", "mi", "mk", "ml", "mn", "mo", "mr", "ms", "mt", "my", "nb", "ne", "nl", "nn", "no", "ny", "oc", "om", "or", "pa", "pl", "ps", "pt", "qu", "rm", "ro", "ru", "sd", "sh", "si", "sk", "sl", "sm", "sn", "so", "sq", "sr", "st", "su", "sv", "sw", "ta", "te", "tg", "th", "ti", "tk", "to", "tr", "tt", "tw", "ug", "uk", "ur", "uz", "vi", "wa", "xh", "yi", "yo", "zh", "zu"}

var dynamicDirectoryPaths = []string{"/Applications", "/bin", "/boot", "/boot/defaults", "/dev", "/etc", "/etc/defaults", "/etc/mail", "/etc/namedb", "/etc/periodic", "/etc/ppp", "/home", "/home/user", "/home/user/dir", "/lib", "/Library", "/lost+found", "/media", "/mnt", "/net", "/Network", "/opt", "/opt/bin", "/opt/include", "/opt/lib", "/opt/sbin", "/opt/share", "/private", "/private/tmp", "/private/var", "/proc", "/rescue", "/root", "/sbin", "/selinux", "/srv", "/sys", "/System", "/tmp", "/Users", "/usr", "/usr/X11R6", "/usr/bin", "/usr/include", "/usr/lib", "/usr/libdata", "/usr/libexec", "/usr/local/bin", "/usr/local/src", "/usr/obj", "/usr/ports", "/usr/sbin", "/usr/share", "/usr/src", "/var", "/var/log", "/var/mail", "/var/spool", "/var/tmp", "/var/yp"}
