package session

func GetEmoji(name string) string {
	animal, found := ParseAnimal(name)
	if !found {
		return ""
	}

	return animalEmojis[animal]
}

func ParseAnimal(name string) (string, bool) {
	_, animal, found := splitName(name)
	if !found {
		return name, false
	}

	return animal, true
}
