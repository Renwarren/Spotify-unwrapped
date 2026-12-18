package gen

import "unwrapped/internal/model"

// groupGenres lists the genres each taste group draws from, by group name.
var groupGenres = map[string][]string{
	"global":            {"pop", "hip hop", "r&b", "rock", "dance pop", "country"},
	"cameroonian-urban": {"makossa", "bikutsi", "afrobeats", "coupé-décalé", "hip hop", "r&b"},
	"afrobeats":         {"afrobeats", "afro pop", "amapiano", "r&b", "dancehall"},
	"j-pop":             {"j-pop", "city pop", "anime", "j-rock", "vocaloid"},
	"k-pop":             {"k-pop", "k-hip hop", "k-r&b", "dance pop", "idol"},
	"art-pop":           {"art pop", "indie pop", "electropop", "hyperpop", "synth-pop"},
	"latin":             {"reggaeton", "latin pop", "corridos tumbados", "salsa", "latin hip hop"},
	"bollywood":         {"bollywood", "filmi", "indian pop", "ghazal", "punjabi pop"},
}

var (
	genreNames []string
	genreIDs   [][]uint16 // by group index: the group's genres as IDs into genreNames
)

func init() {
	byName := map[string]uint16{}
	for _, g := range groups {
		var ids []uint16
		for _, name := range groupGenres[g.name] {
			id, ok := byName[name]
			if !ok {
				id = uint16(len(genreNames))
				byName[name] = id
				genreNames = append(genreNames, name)
			}
			ids = append(ids, id)
		}
		genreIDs = append(genreIDs, ids)
	}
}

// GenreName is the display name of a genre ID.
func GenreName(id uint16) string { return genreNames[id] }

// genresOf gives an artist one to three genres from its group's list, fixed by
// its ID so the catalogue is the same on every run.
func (w *World) genresOf(artist uint32) []uint16 {
	list := genreIDs[w.artistGroup[artist]]
	h := hash(uint64(artist) + 1<<40)
	n := min(1+int(h%3), len(list))
	first := int(h >> 8 % uint64(len(list)))
	out := make([]uint16, n)
	for i := range out {
		out[i] = list[(first+i)%len(list)]
	}
	return out
}

// GenreRows is the artist-to-genre catalogue: about two rows per artist.
func (d *Dataset) GenreRows() []model.ArtistGenre {
	rows := make([]model.ArtistGenre, 0, 2*d.world.artists)
	for a := range uint32(d.world.artists) {
		for _, g := range d.world.genresOf(a) {
			rows = append(rows, model.ArtistGenre{Artist: a, Genre: g})
		}
	}
	return rows
}
