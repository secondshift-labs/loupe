package selfupdate

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"

	"github.com/secondshift-labs/loupe/internal/refusal"
	"github.com/secondshift-labs/loupe/internal/updatecheck"
)

const (
	// Repo is the repository whose workflows sign loupe's attestations.
	Repo = "secondshift-labs/loupe"
	// provenance is the predicate type of the build provenance that release.yml writes for each archive.
	provenance = "https://slsa.dev/provenance/v1"
	// RequireAttestationEnv, when set, refuses a release with no attestation on a machine that has installed none.
	RequireAttestationEnv = "LOUPE_REQUIRE_ATTESTATION"
	// Signer is the certificate identity of the only workflow whose attestation an update accepts: release.yml, as
	// main holds it. --repo alone accepts a workflow on any branch, so it proves only push access. --signer-workflow
	// matches the path as a prefix, so it would also accept a workflow whose name starts release.yml. The identity
	// matches whole. Moving the attest job to another file, or into a reusable workflow, needs a release of loupe
	// that accepts the new identity first.
	Signer = "https://github.com/" + Repo + "/.github/workflows/release.yml@refs/heads/main"
	// signerRef is the ref that the attested archive's source came from.
	signerRef = "refs/heads/main"
)

// teamIdentifier finds each team that `codesign -dv` shows for a binary. A team id is ten letters and digits.
var teamIdentifier = regexp.MustCompile(`(?m)^TeamIdentifier=([A-Z0-9]{10})$`)

// requirement is the code requirement that only a binary signed with a Developer ID of one team meets: the chain
// ends at Apple's root, the certificate above the leaf is the Developer ID one, the leaf is a Developer ID
// Application certificate, and the leaf's subject names the team. team is ten letters and digits, so it holds no quote.
func requirement(team string) string {
	return `anchor apple generic and certificate 1[field.1.2.840.113635.100.6.2.6] exists` +
		` and certificate leaf[field.1.2.840.113635.100.6.1.13] exists and certificate leaf[subject.OU] = "` + team + `"`
}

// signedBy reports whether a binary carries a valid signature that a Developer ID of team made. codesign checks the
// signature here. What `codesign -dv` shows is checked by nothing: an ad-hoc signature can carry any text.
func (e Env) signedBy(ctx context.Context, path, team string) (bool, error) {
	ran := e.run(ctx, "codesign", "--verify", "--strict", "-R="+requirement(team), path)
	if ran.Err != nil {
		return false, fmt.Errorf("run codesign: %w", ran.Err)
	}
	return ran.Status == 0, nil
}

// signer returns the Developer ID team that signed a binary, or nothing for a binary that no Developer ID signed.
// Each team that codesign shows is only a claim, so it counts only when the binary meets that team's requirement.
func (e Env) signer(ctx context.Context, path string) (string, error) {
	ran := e.run(ctx, "codesign", "-dv", "--verbose=4", path)
	if ran.Err != nil {
		return "", fmt.Errorf("run codesign: %w", ran.Err)
	}
	// codesign prints its answer on stderr, and exits 1 for a file that is not signed at all.
	text := string(ran.Stderr) + string(ran.Stdout)
	if ran.Status != 0 {
		if strings.Contains(text, "not signed") {
			return "", nil
		}
		return "", fmt.Errorf("`codesign -dv --verbose=4 %s` exited %d: %s", path, ran.Status, strings.TrimSpace(text))
	}
	var claimed []string
	for _, m := range teamIdentifier.FindAllStringSubmatch(text, -1) {
		if !slices.Contains(claimed, m[1]) {
			claimed = append(claimed, m[1])
		}
	}
	for _, team := range claimed {
		ok, err := e.signedBy(ctx, path, team)
		if err != nil || ok {
			return team, err
		}
	}
	return "", nil
}

// sameSigner is the second check: on macOS, the new binary carries a valid signature of the Developer ID team that
// signed the running one. A running binary that no Developer ID signed asks nothing of the new one, and a line says so.
func (e Env) sameSigner(ctx context.Context, fresh, running string) error {
	if e.GOOS != "darwin" {
		return nil
	}
	team, err := e.signer(ctx, running)
	if err != nil {
		return err
	}
	if team == "" {
		e.say("this loupe carries no Developer ID signature, so the signer of the new binary is not checked")
		return nil
	}
	ok, err := e.signedBy(ctx, fresh, team)
	if err != nil {
		return err
	}
	if !ok {
		return unverified("the new binary carries no valid signature of the Developer ID team "+team+", which signed this loupe", reportIt)
	}
	e.say("the new binary is signed by the Developer ID team %s, as this loupe is", team)
	return nil
}

// reportIt is the fix for a release that failed a check that only its publisher can mend.
const reportIt = "do not install that release, and report it at " + Issues

func unverified(msg, fix string) error { return refusal.New(refusal.ReleaseUnverified, msg, fix) }

// attestedFile, beside the binary, names the first release whose attestation passed for that binary. It sits with
// the binary it guards rather than at the data root, so every process that updates the binary reads it, whatever
// data root that process resolves.
const attestedFile = "loupe.attested"

// ratchet is what attestedFile says.
type ratchet struct {
	path string
	// from is the first version whose attestation passed for this binary, or empty.
	from string
	// err says why the file cannot be read. A damaged record counts as one, so that damage never turns the check off.
	err error
}

func readRatchet(target string) ratchet {
	r := ratchet{path: filepath.Join(filepath.Dir(target), attestedFile)}
	data, err := os.ReadFile(r.path)
	switch {
	case errors.Is(err, fs.ErrNotExist):
	case err != nil:
		r.err = err
	case !updatecheck.IsRelease(strings.TrimSpace(string(data))):
		r.err = fmt.Errorf("%s names no release", r.path)
	default:
		r.from = strings.TrimSpace(string(data))
	}
	return r
}

// attestation is the third check, and says whether an attestation passed. A release whose archive has one MUST pass
// it, on every machine. Once one has passed for this binary, as r records, no release without one replaces it, and
// none does on a machine that sets RequireAttestationEnv. A question that gh could not answer counts as none.
func (e Env) attestation(ctx context.Context, r ratchet, version, archive, digest string) (bool, error) {
	has, asked := e.attested(ctx, digest)
	if asked == nil && has {
		// The host is named, as for the question above, so that a GH_HOST set for another server never splits the two.
		ran := e.run(ctx, "gh", "attestation", "verify", archive, "--hostname", "github.com", "--repo", Repo, "--predicate-type", provenance,
			"--cert-identity", Signer, "--source-ref", signerRef)
		if ran.Err != nil || ran.Status != 0 {
			return false, unverified("the attestation of loupe "+version+" did not pass: "+describe(ran), reportIt)
		}
		e.say("the attestation of loupe %s passed", version)
		return true, nil
	}
	why := ""
	switch {
	case r.err != nil:
		why = "the record of an earlier one cannot be read (" + r.err.Error() + ")"
	case r.from != "":
		// The record is written once the attestation passes, before the swap, so the release may not be installed.
		why = "the attestation of an earlier release passed here (" + r.from + ")"
	case e.getenv(RequireAttestationEnv) != "":
		why = RequireAttestationEnv + " is set"
	}
	switch {
	case why == "" && asked != nil:
		e.say("could not ask GitHub whether loupe %s has an attestation, so it counts as having none: %v", version, asked)
		return false, nil
	case why == "":
		e.say("loupe %s has no attestation", version)
		return false, nil
	case asked != nil:
		return false, unverified("could not ask GitHub whether loupe "+version+" has an attestation, and "+why+": "+asked.Error(),
			"check `gh auth status` and the network, then run loupe update again")
	case r.err != nil:
		return false, unverified("loupe "+version+" has no attestation, and "+why,
			"remove "+r.path+" only if you trust a release without an attestation, then run loupe update again")
	case r.from != "":
		// A release with none, after releases that had one, is what a release that somebody tampered with looks like.
		return false, unverified("loupe "+version+" has no attestation, and "+why, reportIt)
	}
	return false, unverified("loupe "+version+" has no attestation, and "+why, "unset "+RequireAttestationEnv+" to install a release without one")
}

// attested asks GitHub, through gh, whether an archive's digest has build provenance from this repository.
func (e Env) attested(ctx context.Context, digest string) (bool, error) {
	call := "repos/" + Repo + "/attestations/sha256:" + digest
	// A field makes gh send a POST, so the method is named.
	ran := e.run(ctx, "gh", "api", "--hostname", "github.com", "-X", "GET", call, "-f", "predicate_type="+provenance)
	if ran.Err != nil {
		return false, fmt.Errorf("run gh: %w", ran.Err)
	}
	if ran.Status != 0 {
		if strings.Contains(string(ran.Stderr), "HTTP 404") {
			return false, nil
		}
		return false, fmt.Errorf("gh api %s: %s", call, describe(ran))
	}
	var answer struct {
		Attestations []json.RawMessage `json:"attestations"`
	}
	if err := json.Unmarshal(ran.Stdout, &answer); err != nil {
		return false, fmt.Errorf("gh api %s printed no JSON: %w", call, err)
	}
	return len(answer.Attestations) > 0, nil
}

// describe says how a command that failed ended, with the last of what it printed.
func describe(ran Ran) string {
	if ran.Err != nil {
		return ran.Err.Error()
	}
	out := strings.TrimSpace(string(ran.Stderr))
	if out == "" {
		out = strings.TrimSpace(string(ran.Stdout))
	}
	if out == "" {
		return fmt.Sprintf("exit status %d", ran.Status)
	}
	return fmt.Sprintf("exit status %d: %s", ran.Status, out)
}
