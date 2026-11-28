package probe

import (
	"bytes"
	"fmt"
	"net"
	"path/filepath"
	"testing"

	"qqtang/internal/accountauth"
	"qqtang/internal/launchercompat"
	"qqtang/internal/protocol/game"
	gmserver "qqtang/internal/server/gm"
)

// Use the production constructor and real TCP dispatch, including the legacy
// game login. Retaining an old operator config must not retain its old minimum.
func TestReleaseProductionCompatibilityAfterUpgrade(t *testing.T) {
	const currentVersion = launchercompat.CurrentVersion
	for _, configuredMinimum := range []uint32{0, 8, 9, currentVersion - 1} {
		t.Run(fmt.Sprintf("retained_minimum_%d", configuredMinimum), func(t *testing.T) {
			settings := gmserver.NewSettingsStore("")
			if err := settings.Update(gmserver.Settings{ClientRegistrationEnabled: true}); err != nil {
				t.Fatal(err)
			}
			server := tcpIngressTestServer(t, Config{
				DatabasePath:  filepath.Join(t.TempDir(), "players.sqlite"),
				GMSettings:    settings,
				MaxPacketSize: 65536,
				ClientCompatibility: ClientCompatibilityConfig{
					MinimumLauncherVersion: configuredMinimum,
				},
				Listeners: []ListenerConfig{{Name: "release-compatibility", Network: "tcp", Address: "127.0.0.1:0",
					Response: ResponseConfig{QQTLoginSuccess: true}}},
			})
			if server.config.ClientCompatibility.MinimumLauncherVersion != currentVersion || server.adventureSecurity == nil {
				t.Fatalf("production minimum=%d encrypted security=%t, want %d/true",
					server.config.ClientCompatibility.MinimumLauncherVersion, server.adventureSecurity != nil, currentVersion)
			}
			address := server.Addresses()[0].Address
			const existingUIN uint32 = 1_000_777
			const password = "release-test"
			verifier, err := accountauth.NewVerifierWithReader(password, bytes.NewReader(bytes.Repeat([]byte{0x63}, accountauth.SaltSize)))
			if err != nil {
				t.Fatal(err)
			}
			if err := server.playerStore.CreateAccountWithVerifier(t.Context(), existingUIN, game.DefaultPlayerProfile(), verifier); err != nil {
				t.Fatal(err)
			}

			exchange := func(t *testing.T, client net.Conn, message accountauth.Message) accountauth.Message {
				t.Helper()
				if _, err := client.Write(mustAuthFrame(t, message)); err != nil {
					t.Fatal(err)
				}
				return readAuthTestMessage(t, client)
			}
			reject := func(t *testing.T, message accountauth.Message) {
				t.Helper()
				client := districtTestDial(t, address, "")
				defer client.Close()
				response := exchange(t, client, message)
				if response.Type != accountauth.MessageResult || response.Accepted || response.Reason != launchercompat.DefaultUpdateMessage {
					t.Fatalf("old-version response=%+v, want update rejection", response)
				}
				tcpIngressTestClosed(t, client)
				if server.consumeAccountAuth(client.LocalAddr().String(), message.UIN) {
					t.Fatal("old-version request issued a login grant")
				}
			}
			registration, err := accountauth.Unmarshal(registrationTestFrame(t, existingUIN+1, password))
			if err != nil {
				t.Fatal(err)
			}
			for version := uint32(0); version < currentVersion; version++ {
				t.Run(fmt.Sprintf("old_compatibility_%d", version), func(t *testing.T) {
					if version == 0 {
						// Unlike legacy Hello/Register, a zero-version preflight is
						// malformed in the existing wire format and closes silently.
						client := districtTestDial(t, address, "")
						defer client.Close()
						frame := mustAuthFrame(t, accountauth.Message{Type: accountauth.MessageCompatibility, LauncherVersion: 1})
						clear(frame[len(frame)-4:])
						if _, err := client.Write(frame); err != nil {
							t.Fatal(err)
						}
						tcpIngressTestClosed(t, client)
					} else {
						reject(t, accountauth.Message{Type: accountauth.MessageCompatibility, LauncherVersion: version})
					}
					reject(t, accountauth.Message{Type: accountauth.MessageHello, UIN: existingUIN, LauncherVersion: version})
					oldRegistration := registration
					oldRegistration.UIN += version
					oldRegistration.LauncherVersion = version
					reject(t, oldRegistration)
					if _, _, err := server.playerStore.PasswordParameters(t.Context(), oldRegistration.UIN); err == nil {
						t.Fatal("old-version registration created an account")
					}
				})
			}

			t.Run("proof_without_hello_cannot_bypass", func(t *testing.T) {
				client := districtTestDial(t, address, "")
				defer client.Close()
				response := exchange(t, client, accountauth.Message{Type: accountauth.MessageProof, UIN: existingUIN,
					Proof: bytes.Repeat([]byte{0x66}, accountauth.KeySize)})
				if response.Accepted || server.consumeAccountAuth(client.LocalAddr().String(), existingUIN) {
					t.Fatalf("proof without a current-version Hello issued a grant: %+v", response)
				}
			})
			t.Run("legacy_login_without_ticket_cannot_bypass", func(t *testing.T) {
				client := districtTestDial(t, address, "")
				defer client.Close()
				if _, err := client.Write(welcomeLoginRequestPacket(t, existingUIN)); err != nil {
					t.Fatal(err)
				}
				tcpIngressTestClosed(t, client)
			})
			t.Run("current_preflight_is_not_a_login_ticket", func(t *testing.T) {
				client := districtTestDial(t, address, "")
				defer client.Close()
				response := exchange(t, client, accountauth.Message{Type: accountauth.MessageCompatibility, LauncherVersion: currentVersion})
				if !response.Accepted || response.Reason != "ok" {
					t.Fatalf("current preflight rejected: %+v", response)
				}
				if _, err := client.Write(welcomeLoginRequestPacket(t, existingUIN)); err != nil {
					t.Fatal(err)
				}
				tcpIngressTestClosed(t, client)
			})
			t.Run("current_registration_proof_and_legacy_login", func(t *testing.T) {
				const currentUIN = existingUIN + 100
				currentRegistration := registration
				currentRegistration.UIN = currentUIN
				currentRegistration.LauncherVersion = currentVersion
				registerClient := districtTestDial(t, address, "")
				response := exchange(t, registerClient, currentRegistration)
				registerClient.Close()
				if !response.Accepted || response.Reason != "注册成功" {
					t.Fatalf("current registration rejected: %+v", response)
				}
				if _, _, err := server.playerStore.PasswordParameters(t.Context(), currentUIN); err != nil {
					t.Fatalf("current registration did not persist: %v", err)
				}
				authClient := districtTestDial(t, address, "")
				challenge := exchange(t, authClient, accountauth.Message{Type: accountauth.MessageHello, UIN: currentUIN, LauncherVersion: currentVersion})
				if challenge.Type != accountauth.MessageChallenge {
					t.Fatalf("current Hello did not receive a challenge: %+v", challenge)
				}
				proof, key, err := accountauth.ClientProofWithSessionKey([]byte(password), challenge.Salt, challenge.Iterations, challenge.Nonce, currentUIN)
				if err != nil {
					t.Fatal(err)
				}
				clear(key)
				response = exchange(t, authClient, accountauth.Message{Type: accountauth.MessageProof, UIN: currentUIN, Proof: proof})
				authClient.Close()
				if !response.Accepted {
					t.Fatalf("current proof rejected: %+v", response)
				}
				client := districtTestDial(t, address, "")
				defer client.Close()
				if _, err := client.Write(welcomeLoginRequestPacket(t, currentUIN)); err != nil {
					t.Fatal(err)
				}
				frame, err := districtTestReadFrame(client)
				if err != nil {
					t.Fatal(err)
				}
				if login := welcomeLoginResponse(t, frame); login.ResultID != 0 {
					t.Fatalf("current authenticated legacy login rejected: %+v", login)
				}
				if session := districtTestSession(t, server, client); session.adventureSecurity.Load() == nil {
					t.Fatal("current legacy login did not bind encrypted adventure security")
				}
			})
		})
	}
}
