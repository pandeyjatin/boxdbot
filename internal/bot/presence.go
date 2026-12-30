package bot

import (
	"context"
	"log/slog"
	"math/rand/v2"
	"time"

	"github.com/bwmarrin/discordgo"
)

const presenceEvery = 3 * time.Hour

// presence is what the bot shows next to its name. It follows from the time alone,
// so a restart does not change it, and every film and quote has its turn before
// one comes up again.
func presence(now time.Time) discordgo.UpdateStatusData {
	slot := uint64(now.Unix() / int64(presenceEvery/time.Second))
	pick := func(list []string, salt uint64) string {
		n := uint64(len(list))
		return list[rand.New(rand.NewPCG(slot/n, salt)).Perm(len(list))[slot%n]]
	}
	return discordgo.UpdateStatusData{
		Status:     string(discordgo.StatusOnline),
		Activities: []*discordgo.Activity{{Type: discordgo.ActivityTypeWatching, Name: pick(arthouse, 1), State: pick(quotes, 2)}},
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

var arthouse = []string{
	"Stalker", "Mirror", "Andrei Rublev", "Solaris", "Persona", "The Seventh Seal", "Wild Strawberries", "Cries and Whispers",
	"8½", "La Dolce Vita", "L'Avventura", "La Notte", "Red Desert", "Breathless", "Pierrot le Fou", "Contempt",
	"Cléo from 5 to 7", "Vagabond", "Hiroshima Mon Amour", "Last Year at Marienbad", "The 400 Blows", "Au Hasard Balthazar", "Pickpocket", "Playtime",
	"Tokyo Story", "Late Spring", "Ugetsu", "Woman in the Dunes", "Rashomon", "Ikiru", "House", "In the Mood for Love",
	"Chungking Express", "Happy Together", "Yi Yi", "A Brighter Summer Day", "Goodbye, Dragon Inn", "Spring, Summer, Fall, Winter... and Spring", "Close-Up", "Taste of Cherry",
	"Where Is the Friend's House?", "Pather Panchali", "Charulata", "Uncle Boonmee Who Can Recall His Past Lives", "Sátántangó", "Werckmeister Harmonies", "The Turin Horse", "Come and See",
	"The Color of Pomegranates", "Daisies", "The Double Life of Véronique", "Three Colours: Blue", "Paris, Texas", "Wings of Desire", "Aguirre, the Wrath of God", "Ali: Fear Eats the Soul",
	"Jeanne Dielman, 23, quai du Commerce, 1080 Bruxelles", "Beau Travail", "Holy Motors", "Portrait of a Lady on Fire", "Eraserhead", "The Holy Mountain", "Memories of Murder", "The Passion of Joan of Arc",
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
