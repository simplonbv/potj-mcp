package model

import "strings"

// This file follows prompts/search.py in kik-prompts: both must look for the
// same words, or the gallery and this server find different prompts.

const (
	maxWords = 20
	// punctuation around a word is not part of it: "Wat is de Woo?" looks for
	// "Woo".
	punctuation = ".,;:!?…()[]\"'“”„‘’"
)

// commonWords say nothing about what someone looks for, and are in nearly
// every text: the Dutch stop words of PostgreSQL (Snowball), and a few more
// pronouns and question words.
var commonWords = func() map[string]bool {
	words := map[string]bool{}
	for _, word := range strings.Fields(`
		de en van ik te dat die in een hij het niet zijn is was op aan met als voor
		had er maar om hem dan zou of wat mijn men dit zo door over ze zich bij ook
		tot je mij uit der daar haar naar heb hoe heeft hebben deze u want nog zal
		me zij nu ge geen omdat iets worden toch al waren veel meer doen toen moet
		ben zonder kan hun dus alles onder ja eens hier wie werd altijd doch wordt
		wezen kunnen ons zelf tegen na reeds wil kon niets uw iemand geweest andere
		we wij jij jullie waar waarom wanneer welk welke
	`) {
		words[word] = true
	}
	return words
}()

// searchWords returns the words of query to look for, without the common ones.
func searchWords(query string) []string {
	var words []string
	seen := map[string]bool{}
	for _, word := range strings.Fields(query) {
		word = strings.Trim(word, punctuation)
		if word == "" || seen[word] || commonWords[strings.ToLower(word)] {
			continue
		}
		seen[word] = true
		words = append(words, word)
		if len(words) == maxWords {
			break
		}
	}
	return words
}
