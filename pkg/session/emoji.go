package session

func Emoji(name string) string {
	animal, found := Animal(name)
	if !found {
		return ""
	}

	return animalEmojis[animal]
}

func Animal(name string) (string, bool) {
	_, animal, found := splitName(name)
	if !found {
		return name, false
	}

	return animal, true
}
