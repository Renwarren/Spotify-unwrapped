package twin

import "unwrapped/internal/gen"

// PeopleFrom turns generated users into the people twins are matched between,
// indexed by user ID.
func PeopleFrom(users []gen.User) []Person {
	countryID := map[string]uint8{}
	people := make([]Person, len(users))
	for i, u := range users {
		id, ok := countryID[u.Country]
		if !ok {
			id = uint8(len(countryID))
			countryID[u.Country] = id
		}
		people[i] = Person{
			Country:    id,
			Age:        uint8(u.Age),
			City:       u.City,
			BirthMonth: uint8(u.BirthMonth),
			BirthDay:   uint8(u.BirthDay),
		}
	}
	return people
}
