package bot

import (
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"log/slog"
	"math/rand/v2"
	"time"

	"boxdbot/internal/render"

	"github.com/bwmarrin/discordgo"
)

const presenceEvery = 3 * time.Hour

// showing is the film on the bot's profile. It follows from the time alone, so a
// restart does not change it, and every film has its turn before one comes again.
func showing(now time.Time) artFilm {
	slot, n := uint64(now.Unix()/int64(presenceEvery/time.Second)), uint64(len(arthouse))
	return arthouse[rand.New(rand.NewPCG(slot/n, 1)).Perm(len(arthouse))[slot%n]]
}

// presence is the bot's status. Discord shows only one activity for a bot, and lets
// it set no more than this.
func presence(now time.Time) discordgo.UpdateStatusData {
	f := showing(now)
	return discordgo.UpdateStatusData{
		Status: string(discordgo.StatusOnline),
		Activities: []*discordgo.Activity{{
			Type: discordgo.ActivityTypeWatching, Name: f.title, State: fmt.Sprintf("%d · %s · %s", f.year, f.director, f.synopsis),
		}},
	}
}

func (b *Bot) showPresence() {
	if err := b.dg.UpdateStatusComplex(presence(time.Now())); err != nil {
		slog.Warn("setting presence", "err", err) // set again on reconnecting
	}
}

// setBanner puts a picture from the film behind the bot's avatar. If that fails the
// old banner stays.
func (b *Bot) setBanner(ctx context.Context, f artFilm) error {
	ctx, cancel := context.WithTimeout(ctx, commandTimeout)
	defer cancel()
	d, err := b.tmdb.Find(ctx, f.title, f.year)
	if err != nil {
		return err
	}
	if d.Year < f.year-1 || d.Year > f.year+1 { // festival and release can be a year apart
		return fmt.Errorf("TMDB has only %q from %d", d.Title, d.Year)
	}
	img, err := b.draw(ctx, func() ([]byte, error) {
		pic := b.fetchImage(ctx, d.Backdrop, "w1280")
		if pic == nil {
			pic = b.fetchImage(ctx, d.Poster, "w780")
		}
		if pic == nil {
			return nil, errors.New("no picture")
		}
		return render.Banner(pic)
	})
	if err != nil {
		return err
	}
	// Discord may ask for a long wait here, by when another film could be showing.
	_, err = b.dg.UserUpdate("", "", "data:image/jpeg;base64,"+base64.StdEncoding.EncodeToString(img),
		discordgo.WithContext(ctx), discordgo.WithRetryOnRatelimit(false))
	return err
}

func (b *Bot) showBanner(ctx context.Context) {
	if !b.tmdb.Enabled() {
		return
	}
	f := showing(time.Now())
	if err := b.setBanner(ctx, f); err != nil {
		slog.Warn("setting banner", "film", f.title, "err", err)
	}
}

// presenceLoop changes the film. The banner outlasts a lost connection, so unlike
// the status it is not set on reconnecting, which would use up Discord's limit.
func (b *Bot) presenceLoop(ctx context.Context) {
	b.showBanner(ctx)
	for sleep(ctx, time.Until(time.Now().Truncate(presenceEvery).Add(presenceEvery+time.Second))) {
		b.showPresence()
		b.showBanner(ctx)
	}
}

type artFilm struct {
	title    string
	year     int
	director string
	synopsis string
}

// Discord allows 128 characters for the title, and for the rest together.
var arthouse = []artFilm{
	{"Stalker", 1979, "Andrei Tarkovsky", "A guide leads two men into the Zone, where a room grants wishes."},
	{"Mirror", 1975, "Andrei Tarkovsky", "A dying poet drifts through memories of childhood and war."},
	{"Andrei Rublev", 1966, "Andrei Tarkovsky", "An icon painter keeps, and loses, his faith in a brutal Russia."},
	{"Solaris", 1972, "Andrei Tarkovsky", "A psychologist in orbit is visited by his dead wife."},
	{"Persona", 1966, "Ingmar Bergman", "A nurse and her silent patient begin to blur into one."},
	{"The Seventh Seal", 1957, "Ingmar Bergman", "A knight home from the Crusades plays chess with Death."},
	{"Wild Strawberries", 1957, "Ingmar Bergman", "An old professor revisits his life on a long drive."},
	{"Cries and Whispers", 1972, "Ingmar Bergman", "Two sisters and a maid keep watch over a dying woman."},
	{"8½", 1963, "Federico Fellini", "A director with no ideas left retreats into his dreams."},
	{"La Dolce Vita", 1960, "Federico Fellini", "A gossip reporter spends seven nights adrift in Rome."},
	{"L'Avventura", 1960, "Michelangelo Antonioni", "A woman vanishes on an island, and the search slowly fades."},
	{"La Notte", 1961, "Michelangelo Antonioni", "A marriage quietly comes apart over one night in Milan."},
	{"Red Desert", 1964, "Michelangelo Antonioni", "A troubled woman wanders a poisoned industrial landscape."},
	{"Breathless", 1960, "Jean-Luc Godard", "A petty thief on the run hides out with an American in Paris."},
	{"Pierrot le Fou", 1965, "Jean-Luc Godard", "A bored husband flees south with a girl chased by gangsters."},
	{"Contempt", 1963, "Jean-Luc Godard", "A screenwriter loses his wife's respect on a film set."},
	{"Cléo from 5 to 7", 1962, "Agnès Varda", "A singer wanders Paris while she waits for test results."},
	{"Vagabond", 1985, "Agnès Varda", "The last weeks of a drifter, told by those who met her."},
	{"Hiroshima Mon Amour", 1959, "Alain Resnais", "Two lovers in Hiroshima talk about memory and forgetting."},
	{"Last Year at Marienbad", 1961, "Alain Resnais", "A man insists they met last year. She doesn't remember."},
	{"The 400 Blows", 1959, "François Truffaut", "A neglected boy in Paris slips into petty crime."},
	{"Au Hasard Balthazar", 1966, "Robert Bresson", "A donkey passes from owner to owner, bearing their cruelty."},
	{"Pickpocket", 1959, "Robert Bresson", "A lonely young man finds his calling in other people's pockets."},
	{"Playtime", 1967, "Jacques Tati", "Monsieur Hulot gets lost in a Paris of glass and steel."},
	{"Tokyo Story", 1953, "Yasujirō Ozu", "An ageing couple visit children too busy to see them."},
	{"Late Spring", 1949, "Yasujirō Ozu", "A devoted daughter is pressed to marry and leave her father."},
	{"Ugetsu", 1953, "Kenji Mizoguchi", "A potter chases wartime riches and falls for a ghost."},
	{"Woman in the Dunes", 1964, "Hiroshi Teshigahara", "An insect collector is trapped in a sand pit with a widow."},
	{"Rashomon", 1950, "Akira Kurosawa", "One crime, four witnesses, and no two stories alike."},
	{"Ikiru", 1952, "Akira Kurosawa", "A dying bureaucrat looks for one thing worth doing."},
	{"House", 1977, "Nobuhiko Obayashi", "Seven schoolgirls visit an aunt whose house likes to eat."},
	{"In the Mood for Love", 2000, "Wong Kar-wai", "Two neighbours realise their spouses are having an affair."},
	{"Chungking Express", 1994, "Wong Kar-wai", "Two lovesick cops, a smuggler in a wig and a snack bar."},
	{"Happy Together", 1997, "Wong Kar-wai", "A couple from Hong Kong falls apart in Buenos Aires."},
	{"Yi Yi", 2000, "Edward Yang", "A Taipei family gets through one year, wedding to funeral."},
	{"A Brighter Summer Day", 1991, "Edward Yang", "First love and street gangs in 1960s Taipei."},
	{"Goodbye, Dragon Inn", 2003, "Tsai Ming-liang", "The last screening at a leaking old cinema."},
	{"Spring, Summer, Fall, Winter... and Spring", 2003, "Kim Ki-duk", "A monk's life in seasons, at a temple on a lake."},
	{"Close-Up", 1990, "Abbas Kiarostami", "A man is tried for pretending to be a famous director."},
	{"Taste of Cherry", 1997, "Abbas Kiarostami", "A man drives around Tehran looking for someone to bury him."},
	{"Where Is the Friend's House?", 1987, "Abbas Kiarostami", "A boy sets out to return his classmate's notebook."},
	{"Pather Panchali", 1955, "Satyajit Ray", "A poor boy and his sister grow up in rural Bengal."},
	{"Charulata", 1964, "Satyajit Ray", "A lonely wife is drawn to her husband's cousin."},
	{"Uncle Boonmee Who Can Recall His Past Lives", 2010, "Apichatpong Weerasethakul", "A dying man is joined by ghosts of his family."},
	{"Sátántangó", 1994, "Béla Tarr", "A con man returns to a collapsing farm, for seven hours."},
	{"Werckmeister Harmonies", 2000, "Béla Tarr, Ágnes Hranitzky", "A circus whale brings unrest to a frozen town."},
	{"The Turin Horse", 2011, "Béla Tarr, Ágnes Hranitzky", "A father, a daughter and a horse as the world runs down."},
	{"Come and See", 1985, "Elem Klimov", "A Belarusian boy joins the partisans and sees hell."},
	{"The Color of Pomegranates", 1969, "Sergei Parajanov", "The life of the poet Sayat-Nova, told in tableaux."},
	{"Daisies", 1966, "Věra Chytilová", "Two girls decide that if the world is spoiled, they will be too."},
	{"The Double Life of Véronique", 1991, "Krzysztof Kieślowski", "Two identical women, strangers, sense each other."},
	{"Three Colours: Blue", 1993, "Krzysztof Kieślowski", "A widow tries to cut every tie to her past."},
	{"Paris, Texas", 1984, "Wim Wenders", "A man walks out of the desert to find his family."},
	{"Wings of Desire", 1987, "Wim Wenders", "An angel over Berlin falls for a trapeze artist."},
	{"Aguirre, the Wrath of God", 1972, "Werner Herzog", "A mad conquistador drifts downriver after El Dorado."},
	{"Ali: Fear Eats the Soul", 1974, "Rainer Werner Fassbinder", "A widow and a younger Moroccan worker face the gossip."},
	{"Jeanne Dielman, 23, quai du Commerce, 1080 Bruxelles", 1975, "Chantal Akerman", "Three days of a widow's routine as it starts to slip."},
	{"Beau Travail", 1999, "Claire Denis", "A Foreign Legion sergeant is undone by envy."},
	{"Holy Motors", 2012, "Leos Carax", "A man rides a limousine through Paris from life to life."},
	{"Portrait of a Lady on Fire", 2019, "Céline Sciamma", "A painter must secretly paint a reluctant bride."},
	{"Eraserhead", 1977, "David Lynch", "A nervous man is left alone with a very strange baby."},
	{"The Holy Mountain", 1973, "Alejandro Jodorowsky", "A thief and an alchemist seek the secret of immortality."},
	{"Memories of Murder", 2003, "Bong Joon Ho", "Small-town detectives flounder after a serial killer."},
	{"The Passion of Joan of Arc", 1928, "Carl Theodor Dreyer", "Joan faces her judges, almost entirely in close-up."},
}
