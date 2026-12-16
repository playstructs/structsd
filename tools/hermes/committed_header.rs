//! Recover a Tendermint header from the host's committed SDK transaction.
//! The witness must remain independent of the header under examination.
use ibc_proto::cosmos::tx::v1beta1::{TxBody, TxRaw};
use ibc_proto::ibc::core::client::v1::MsgUpdateClient;
use ibc_relayer_types::core::ics02_client::{
    events::UpdateClient,
    header::{AnyHeader, Header},
    msgs::update_client::TYPE_URL,
};
use prost::Message;
use sha2::{Digest, Sha256};
use tendermint::{abci::Event, Hash};

pub(super) fn recover(
    tx: &[u8],
    hash: Hash,
    success: bool,
    unique: bool,
    event: &Event,
    update: &UpdateClient,
) -> Result<AnyHeader, &'static str> {
    if !success || Hash::Sha256(Sha256::digest(tx).into()) != hash {
        return Err("failed transaction or wrong transaction hash");
    }
    if !unique {
        return Err("ambiguous client update");
    }
    let mut index = None;
    for attr in &event.attributes {
        if attr.key_str().ok() == Some("msg_index") {
            if index.is_some() {
                return Err("duplicate message index");
            }
            index = Some(
                attr.value_str()
                    .map_err(|_| "invalid index")?
                    .parse::<usize>()
                    .map_err(|_| "invalid index")?,
            );
        }
    }
    let raw = TxRaw::decode(tx).map_err(|_| "invalid TxRaw")?;
    let body = TxBody::decode(raw.body_bytes.as_slice()).map_err(|_| "invalid TxBody")?;
    let msg = body
        .messages
        .get(index.ok_or("missing message index")?)
        .ok_or("message index out of bounds")?;
    if msg.type_url != TYPE_URL {
        return Err("indexed message is not MsgUpdateClient");
    }
    let decoded =
        MsgUpdateClient::decode(msg.value.as_slice()).map_err(|_| "invalid MsgUpdateClient")?;
    if decoded.client_id != update.client_id().as_str() {
        return Err("client id mismatch");
    }
    let header = AnyHeader::try_from(decoded.client_message.ok_or("missing client message")?)
        .map_err(|_| "invalid client header")?;
    if header.height() != update.consensus_height() || header.client_type() != update.client_type()
    {
        return Err("header does not match update event");
    }
    Ok(header)
}

#[cfg(test)]
mod committed_header_tests {
    use super::*;
    use ibc_proto::google::protobuf::Any;
    use ibc_relayer_types::{core::ics02_client::events::Attributes, Height};

    // Public MsgUpdateClient bytes from the local two-validator rehearsal.
    fn message() -> Any {
        Any {
            type_url: TYPE_URL.into(),
            value: hex::decode(include_str!("update.hex").trim()).unwrap(),
        }
    }

    fn update() -> UpdateClient {
        UpdateClient {
            common: Attributes {
                client_id: "07-tendermint-0".parse().unwrap(),
                consensus_height: Height::new(2, 9).unwrap(),
                ..Default::default()
            },
            header: None,
        }
    }

    fn tx(messages: Vec<Any>) -> Vec<u8> {
        let body = TxBody {
            messages,
            ..Default::default()
        };
        TxRaw {
            body_bytes: body.encode_to_vec(),
            ..Default::default()
        }
        .encode_to_vec()
    }

    fn extract(
        data: &[u8],
        indexes: &[&str],
        update: &UpdateClient,
    ) -> Result<AnyHeader, &'static str> {
        let event = Event::new("update_client", indexes.iter().map(|s| ("msg_index", *s)));
        recover(
            data,
            Hash::Sha256(Sha256::digest(data).into()),
            true,
            true,
            &event,
            update,
        )
    }

    #[test]
    fn single_and_batched() {
        let raw = tx(vec![message()]);
        let expected = extract(&raw, &["0"], &update()).unwrap();
        let batch = tx(vec![Any::default(), message()]);
        assert_eq!(expected, extract(&batch, &["1"], &update()).unwrap());
        assert!(extract(&batch, &["0"], &update()).is_err());
    }

    #[test]
    fn missing_duplicate_or_bad_index() {
        let raw = tx(vec![message()]);
        for indexes in [vec![], vec!["0", "0"], vec!["1"], vec!["-1"], vec!["x"]] {
            assert!(extract(&raw, &indexes, &update()).is_err());
        }
    }

    #[test]
    fn rejects_wrong_client_height_or_revision() {
        let raw = tx(vec![message()]);
        let mut event = update();
        event.common.client_id = "07-tendermint-2".parse().unwrap();
        assert!(extract(&raw, &["0"], &event).is_err());
        for h in [Height::new(1, 9).unwrap(), Height::new(2, 8).unwrap()] {
            let mut event = update();
            event.common.consensus_height = h;
            assert!(extract(&raw, &["0"], &event).is_err());
        }
    }

    #[test]
    fn rejects_failed_ambiguous_or_substituted_transactions() {
        let raw = tx(vec![message()]);
        let event = Event::new("update_client", [("msg_index", "0")]);
        let hash = Hash::Sha256(Sha256::digest(&raw).into());
        for (hash, success, unique) in [
            (hash, false, true),
            (hash, true, false),
            (Hash::None, true, true),
        ] {
            assert!(recover(&raw, hash, success, unique, &event, &update()).is_err());
        }
    }

    #[test]
    fn rejects_bad_envelopes() {
        assert!(extract(&[0xff], &["0"], &update()).is_err());
        let mut msg = message();
        msg.value = vec![0xff];
        assert!(extract(&tx(vec![msg]), &["0"], &update()).is_err());
        let mut bad = MsgUpdateClient::decode(message().value.as_slice()).unwrap();
        for payload in [None, Some(Any::default())] {
            bad.client_message = payload;
            let msg = Any {
                value: bad.encode_to_vec(),
                ..message()
            };
            assert!(extract(&tx(vec![msg]), &["0"], &update()).is_err());
        }
    }
}
