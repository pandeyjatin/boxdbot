package bot

import (
	"context"
	"fmt"
	"log/slog"
	"math/rand/v2"
	"time"

	"github.com/bwmarrin/discordgo"
)

const presenceEvery = 3 * time.Hour

// presence is what the bot shows on its profile: a quote as its custom status and
// a film it is watching. It follows from the time alone, so a restart does not
// change it, and every film and quote has its turn before one comes up again.
func presence(now time.Time) discordgo.UpdateStatusData {
	slot := uint64(now.Unix() / int64(presenceEvery/time.Second))
	turn := func(size int, salt uint64) int {
		n := uint64(size)
		return rand.New(rand.NewPCG(slot/n, salt)).Perm(size)[slot%n]
	}
	f, quote := arthouse[turn(len(arthouse), 1)], quotes[turn(len(quotes), 2)]
	return discordgo.UpdateStatusData{
		Status: string(discordgo.StatusOnline),
		// The quote is first in case Discord shows only one of them.
		Activities: []*discordgo.Activity{
			{Type: discordgo.ActivityTypeCustom, Name: "Custom Status", State: quote},
			{Type: discordgo.ActivityTypeWatching, Name: f.title, State: fmt.Sprintf("%d · %s", f.year, f.director)},
		},
	}
}

func (b *Bot) showPresence() {
	if err := b.dg.UpdateStatusComplex(presence(time.Now())); err != nil {
		slog.Warn("setting presence", "err", err) // set again on reconnecting
	}
}

func (b *Bot) presenceLoop(ctx context.Context) {
	for sleep(ctx, time.Until(time.Now().Truncate(presenceEvery).Add(presenceEvery+time.Second))) {
		b.showPresence()
	}
}

// Discord allows 128 characters for each of these.

var arthouse = []struct {
	title    string
	year     int
	director string
}{
	{"Stalker", 1979, "Andrei Tarkovsky"},
	{"Mirror", 1975, "Andrei Tarkovsky"},
	{"Andrei Rublev", 1966, "Andrei Tarkovsky"},
	{"Solaris", 1972, "Andrei Tarkovsky"},
	{"Persona", 1966, "Ingmar Bergman"},
	{"The Seventh Seal", 1957, "Ingmar Bergman"},
	{"Wild Strawberries", 1957, "Ingmar Bergman"},
	{"Cries and Whispers", 1972, "Ingmar Bergman"},
	{"8½", 1963, "Federico Fellini"},
	{"La Dolce Vita", 1960, "Federico Fellini"},
	{"L'Avventura", 1960, "Michelangelo Antonioni"},
	{"La Notte", 1961, "Michelangelo Antonioni"},
	{"Red Desert", 1964, "Michelangelo Antonioni"},
	{"Breathless", 1960, "Jean-Luc Godard"},
	{"Pierrot le Fou", 1965, "Jean-Luc Godard"},
	{"Contempt", 1963, "Jean-Luc Godard"},
	{"Cléo from 5 to 7", 1962, "Agnès Varda"},
	{"Vagabond", 1985, "Agnès Varda"},
	{"Hiroshima Mon Amour", 1959, "Alain Resnais"},
	{"Last Year at Marienbad", 1961, "Alain Resnais"},
	{"The 400 Blows", 1959, "François Truffaut"},
	{"Au Hasard Balthazar", 1966, "Robert Bresson"},
	{"Pickpocket", 1959, "Robert Bresson"},
	{"Playtime", 1967, "Jacques Tati"},
	{"Tokyo Story", 1953, "Yasujirō Ozu"},
	{"Late Spring", 1949, "Yasujirō Ozu"},
	{"Ugetsu", 1953, "Kenji Mizoguchi"},
	{"Woman in the Dunes", 1964, "Hiroshi Teshigahara"},
	{"Rashomon", 1950, "Akira Kurosawa"},
	{"Ikiru", 1952, "Akira Kurosawa"},
	{"House", 1977, "Nobuhiko Obayashi"},
	{"In the Mood for Love", 2000, "Wong Kar-wai"},
	{"Chungking Express", 1994, "Wong Kar-wai"},
	{"Happy Together", 1997, "Wong Kar-wai"},
	{"Yi Yi", 2000, "Edward Yang"},
	{"A Brighter Summer Day", 1991, "Edward Yang"},
	{"Goodbye, Dragon Inn", 2003, "Tsai Ming-liang"},
	{"Spring, Summer, Fall, Winter... and Spring", 2003, "Kim Ki-duk"},
	{"Close-Up", 1990, "Abbas Kiarostami"},
	{"Taste of Cherry", 1997, "Abbas Kiarostami"},
	{"Where Is the Friend's House?", 1987, "Abbas Kiarostami"},
	{"Pather Panchali", 1955, "Satyajit Ray"},
	{"Charulata", 1964, "Satyajit Ray"},
	{"Uncle Boonmee Who Can Recall His Past Lives", 2010, "Apichatpong Weerasethakul"},
	{"Sátántangó", 1994, "Béla Tarr"},
	{"Werckmeister Harmonies", 2000, "Béla Tarr, Ágnes Hranitzky"},
	{"The Turin Horse", 2011, "Béla Tarr, Ágnes Hranitzky"},
	{"Come and See", 1985, "Elem Klimov"},
	{"The Color of Pomegranates", 1969, "Sergei Parajanov"},
	{"Daisies", 1966, "Věra Chytilová"},
	{"The Double Life of Véronique", 1991, "Krzysztof Kieślowski"},
	{"Three Colours: Blue", 1993, "Krzysztof Kieślowski"},
	{"Paris, Texas", 1984, "Wim Wenders"},
	{"Wings of Desire", 1987, "Wim Wenders"},
	{"Aguirre, the Wrath of God", 1972, "Werner Herzog"},
	{"Ali: Fear Eats the Soul", 1974, "Rainer Werner Fassbinder"},
	{"Jeanne Dielman, 23, quai du Commerce, 1080 Bruxelles", 1975, "Chantal Akerman"},
	{"Beau Travail", 1999, "Claire Denis"},
	{"Holy Motors", 2012, "Leos Carax"},
	{"Portrait of a Lady on Fire", 2019, "Céline Sciamma"},
	{"Eraserhead", 1977, "David Lynch"},
	{"The Holy Mountain", 1973, "Alejandro Jodorowsky"},
	{"Memories of Murder", 2003, "Bong Joon Ho"},
	{"The Passion of Joan of Arc", 1928, "Carl Theodor Dreyer"},
}

var quotes = []string{
	"Here's looking at you, kid.",                       // Casablanca
	"We'll always have Paris.",                          // Casablanca
	"Round up the usual suspects.",                      // Casablanca
	"Frankly, my dear, I don't give a damn.",            // Gone with the Wind
	"After all, tomorrow is another day!",               // Gone with the Wind
	"There's no place like home.",                       // The Wizard of Oz
	"Toto, I've a feeling we're not in Kansas anymore.", // The Wizard of Oz
	"Rosebud.", // Citizen Kane
	"I am big. It's the pictures that got small.",                 // Sunset Boulevard
	"All right, Mr. DeMille, I'm ready for my close-up.",          // Sunset Boulevard
	"Fasten your seatbelts. It's going to be a bumpy night.",      // All About Eve
	"I coulda been a contender.",                                  // On the Waterfront
	"Well, nobody's perfect.",                                     // Some Like It Hot
	"They call me Mister Tibbs!",                                  // In the Heat of the Night
	"What we've got here is failure to communicate.",              // Cool Hand Luke
	"Open the pod bay doors, HAL.",                                // 2001: A Space Odyssey
	"I'm walking here!",                                           // Midnight Cowboy
	"I'm gonna make him an offer he can't refuse.",                // The Godfather
	"Forget it, Jake. It's Chinatown.",                            // Chinatown
	"You're gonna need a bigger boat.",                            // Jaws
	"You talkin' to me?",                                          // Taxi Driver
	"May the Force be with you.",                                  // Star Wars
	"I love the smell of napalm in the morning.",                  // Apocalypse Now
	"Here's Johnny!",                                              // The Shining
	"All those moments will be lost in time, like tears in rain.", // Blade Runner
	"E.T. phone home.",                                            // E.T. the Extra-Terrestrial
	"Say hello to my little friend!",                              // Scarface
	"I'll be back.",                                               // The Terminator
	"Roads? Where we're going, we don't need roads.",              // Back to the Future
	"Nobody puts Baby in a corner.",                               // Dirty Dancing
	"As you wish.",                                                // The Princess Bride
	"Seize the day, boys. Make your lives extraordinary.",         // Dead Poets Society
	"Hasta la vista, baby.",                                       // Terminator 2: Judgment Day
	"There's no crying in baseball!",                              // A League of Their Own
	"You can't handle the truth!",                                 // A Few Good Men
	"Get busy living, or get busy dying.",                         // The Shawshank Redemption
	"Houston, we have a problem.",                                 // Apollo 13
	"To infinity and beyond!",                                     // Toy Story
	"The greatest trick the Devil ever pulled was convincing the world he didn't exist.", // The Usual Suspects
	"I'm the king of the world!", // Titanic
	"The Dude abides.",           // The Big Lebowski
	"The first rule of Fight Club is: you do not talk about Fight Club.", // Fight Club
	"I see dead people.",                           // The Sixth Sense
	"With great power comes great responsibility.", // Spider-Man
	"Just keep swimming.",                          // Finding Nemo
	"I drink your milkshake!",                      // There Will Be Blood
	"Why so serious?",                              // The Dark Knight
}
