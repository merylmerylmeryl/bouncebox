import SwiftUI

/// The bucket and its read-only key, the cellular switch, and what the last sync skipped.
struct SettingsScreen: View {
    let sync: SyncModel

    @Environment(\.dismiss) private var dismiss
    @State private var bucket = ""
    @State private var region = "us-east-1"
    @State private var accessKeyID = ""
    @State private var secret = ""
    @State private var problem: String?
    @State private var confirmingDisconnect = false

    var body: some View {
        @Bindable var sync = sync
        NavigationStack {
            Form {
                Section {
                    field("Bucket", text: $bucket)
                    field("Region", text: $region)
                    field("Access key ID", text: $accessKeyID)
                    SecureField(sync.connection == nil ? "Secret access key" : "Secret access key (saved)", text: $secret)
                        .accessibilityIdentifier("Secret access key")
                    Button(sync.connection == nil ? "Connect" : "Save", action: save)
                        .accessibilityIdentifier("save-connection")
                        .fontWeight(.semibold)
                        .disabled(bucket.isEmpty || accessKeyID.isEmpty || (secret.isEmpty && sync.connection == nil))
                    if let problem {
                        Text(problem).foregroundStyle(Theme.fuchsia)
                    }
                } header: {
                    Text("Your bucket")
                } footer: {
                    Text("Use the read-only key made for the phone (bouncebox-phone), never the Mac's. It's kept in this iPhone's Keychain and only used to sign requests to your bucket.")
                }

                Section {
                    Toggle("Sync over cellular", isOn: $sync.allowCellular)
                    LabeledContent("Songs on this iPhone", value: sync.storageUsed.formatted(.byteCount(style: .file)))
                }

                if !sync.problems.isEmpty {
                    Section {
                        ForEach(sync.problems, id: \.self) { Text($0).font(.footnote) }
                    } header: {
                        Text("Skipped")
                    } footer: {
                        Text("These are tried again at the next sync.")
                    }
                }

                if sync.connection != nil {
                    Section {
                        Button("Disconnect", role: .destructive) { confirmingDisconnect = true }
                            .confirmationDialog("Forget the bucket and its key?", isPresented: $confirmingDisconnect, titleVisibility: .visible) {
                                Button("Disconnect", role: .destructive) {
                                    sync.disconnect()
                                    dismiss()
                                }
                            } message: {
                                Text("The songs on this iPhone stay.")
                            }
                    }
                }
            }
            .scrollContentBackground(.hidden)
            .background(Theme.page)
            .navigationTitle("Settings")
            .navigationBarTitleDisplayMode(.inline)
            .toolbar {
                ToolbarItem(placement: .confirmationAction) { Button("Done") { dismiss() } }
            }
        }
        .tint(Theme.outline)
        .preferredColorScheme(.dark)
        .onAppear {
            guard let saved = sync.connection else { return }
            (bucket, region, accessKeyID) = saved
        }
    }

    private func field(_ name: String, text: Binding<String>) -> some View {
        TextField(name, text: text)
            .textInputAutocapitalization(.never)
            .autocorrectionDisabled()
            .accessibilityIdentifier(name)
    }

    private func save() {
        do {
            try sync.connect(BucketSettings(
                bucket: bucket, region: region, accessKeyID: accessKeyID,
                secret: secret.isEmpty ? sync.savedSecret ?? "" : secret
            ))
            dismiss()
        } catch {
            problem = error.localizedDescription
        }
    }
}
